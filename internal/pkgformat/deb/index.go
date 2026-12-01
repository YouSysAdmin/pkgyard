package deb

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"crypto/md5"  //nolint:gosec // a Release lists MD5Sum, apt reads the stronger ones beside it.
	"crypto/sha1" //nolint:gosec // as MD5 above.
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"

	"github.com/ulikunitz/xz"

	"github.com/yousysadmin/pkgyard/internal/pkgformat"
)

// archAll is the architecture of a package that runs anywhere. It is listed in every architecture's Packages.
const archAll = "all"

// dropped are the fields a control paragraph may carry that the index writes itself.
var dropped = map[string]bool{"Filename": true, "Size": true, "MD5sum": true, "SHA1": true, "SHA256": true, "SHA512": true}

// Index builds a suite: a Packages file, plain, gzip and xz, for every component and architecture, the Release that
// lists them with their digests, its clear signed InRelease and its detached Release.gpg. A component holding no
// package of an architecture gets an empty Packages, so apt finds every file the Release names. Every Packages is
// served by its digest too, by-hash/SHA256/<digest> and by-hash/SHA512/<digest> beside it, and the Release says so
// (Acquire-By-Hash): a client holding an older Release still gets the files it names while a new one is published.
func (Format) Index(in pkgformat.IndexInput) ([]pkgformat.File, error) {
	components, arches := layout(in.Packages, in.Arches)
	base := "dists/" + in.Dist + "/"

	var files []pkgformat.File
	var listed []pkgformat.File
	for _, comp := range components {
		for _, arch := range arches {
			plain := packagesFile(in.Packages, comp, arch)
			gz, err := gzipped(plain)
			if err != nil {
				return nil, err
			}

			xzd, err := xzipped(plain)
			if err != nil {
				return nil, err
			}

			dir := comp + "/binary-" + arch + "/"
			listed = append(listed,
				pkgformat.File{Path: dir + "Packages", Data: plain},
				pkgformat.File{Path: dir + "Packages.gz", Data: gz},
				pkgformat.File{Path: dir + "Packages.xz", Data: xzd},
			)
		}
	}

	release := releaseFile(in, components, arches, listed)
	inRelease, err := in.Signer.ClearSign(release)
	if err != nil {
		return nil, fmt.Errorf("signing InRelease: %w", err)
	}

	detached, err := in.Signer.DetachSign(release)
	if err != nil {
		return nil, fmt.Errorf("signing Release.gpg: %w", err)
	}

	for _, f := range listed {
		files = append(files, pkgformat.File{Path: base + f.Path, Data: f.Data})
		parent, _, _ := strings.CutLast(f.Path, "/")
		dir := base + parent + "/by-hash/"
		files = append(files,
			pkgformat.File{Path: dir + "SHA256/" + sha256Hex(f.Data), Data: f.Data},
			pkgformat.File{Path: dir + "SHA512/" + sha512Hex(f.Data), Data: f.Data},
		)
	}

	return append(files,
		pkgformat.File{Path: base + "Release", Data: release},
		pkgformat.File{Path: base + "InRelease", Data: inRelease},
		pkgformat.File{Path: base + "Release.gpg", Data: detached},
	), nil
}

// layout is the suite's components, sorted, and the architectures it is built for, see pkgformat.IndexArches.
func layout(pkgs []pkgformat.IndexPackage, configured []string) (components, arches []string) {
	for _, p := range pkgs {
		if !slices.Contains(components, p.Component) {
			components = append(components, p.Component)
		}
	}

	slices.Sort(components)

	return components, pkgformat.IndexArches(pkgs, configured, archAll)
}

// packagesFile lists the component's packages of the architecture, and its all packages, by name and version.
func packagesFile(pkgs []pkgformat.IndexPackage, component, arch string) []byte {
	var list []pkgformat.IndexPackage
	for _, p := range pkgs {
		if p.Component == component && (p.Arch == arch || p.Arch == archAll) {
			list = append(list, p)
		}
	}

	slices.SortFunc(list, func(a, b pkgformat.IndexPackage) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.Version, b.Version), cmp.Compare(a.Arch, b.Arch))
	})

	var b bytes.Buffer
	for i, p := range list {
		if i > 0 {
			b.WriteString("\n")
		}

		control, _ := p.Fields[FieldControl].(string)
		b.WriteString(withoutFields(control, dropped))
		fmt.Fprintf(&b, "Filename: %s\nSize: %d\nMD5sum: %s\nSHA1: %s\nSHA256: %s\nSHA512: %s\n",
			p.Path, p.Size, p.MD5, p.SHA1, p.SHA256, p.SHA512)
	}

	return b.Bytes()
}

// withoutFields is a paragraph without the named fields, continuation lines and all, ending in a newline.
func withoutFields(paragraph string, drop map[string]bool) string {
	var b strings.Builder
	skipping := false
	for line := range strings.SplitSeq(strings.TrimSpace(paragraph), "\n") {
		if line == "" {
			continue
		}

		if line[0] != ' ' && line[0] != '\t' {
			key, _, _ := strings.Cut(line, ":")
			skipping = drop[strings.TrimSpace(key)]
		}

		if !skipping {
			b.WriteString(line)
			b.WriteString("\n")
		}
	}

	return b.String()
}

// releaseFile is the suite's Release: who it is, when, what it holds, and every index file with its size and
// digests, by path from the suite's directory.
func releaseFile(in pkgformat.IndexInput, components, arches []string, listed []pkgformat.File) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "Origin: %s\nLabel: %s\nSuite: %s\nCodename: %s\n", in.Origin, in.Repo, in.Dist, in.Dist)
	fmt.Fprintf(&b, "Date: %s\n", in.Now.UTC().Format("Mon, 02 Jan 2006 15:04:05 UTC"))
	fmt.Fprintf(&b, "Architectures: %s\nComponents: %s\n", strings.Join(arches, " "), strings.Join(components, " "))
	fmt.Fprintf(&b, "Description: %s %s\n", in.Origin, in.Repo)
	b.WriteString("Acquire-By-Hash: yes\n")

	for _, sum := range []struct {
		name string
		hash func([]byte) string
	}{
		{"MD5Sum", func(d []byte) string { s := md5.Sum(d); return hex.EncodeToString(s[:]) }}, //nolint:gosec // see the import.
		{"SHA1", func(d []byte) string { s := sha1.Sum(d); return hex.EncodeToString(s[:]) }},  //nolint:gosec // see the import.
		{"SHA256", sha256Hex},
		{"SHA512", sha512Hex},
	} {
		b.WriteString(sum.name)
		b.WriteString(":\n")
		for _, f := range listed {
			fmt.Fprintf(&b, " %s %d %s\n", sum.hash(f.Data), len(f.Data), f.Path)
		}
	}

	return b.Bytes()
}

func sha256Hex(d []byte) string { s := sha256.Sum256(d); return hex.EncodeToString(s[:]) }

func sha512Hex(d []byte) string { s := sha512.Sum512(d); return hex.EncodeToString(s[:]) }

// gzipped compresses without a name or a time, so the same Packages compresses to the same bytes.
func gzipped(data []byte) ([]byte, error) {
	var b bytes.Buffer
	w, err := gzip.NewWriterLevel(&b, gzip.BestCompression)
	if err != nil {
		return nil, err
	}

	if _, err := w.Write(data); err != nil {
		return nil, err
	}

	if err := w.Close(); err != nil {
		return nil, err
	}

	return b.Bytes(), nil
}

func xzipped(data []byte) ([]byte, error) {
	var b bytes.Buffer
	w, err := xz.NewWriter(&b)
	if err != nil {
		return nil, err
	}

	if _, err := w.Write(data); err != nil {
		return nil, err
	}

	if err := w.Close(); err != nil {
		return nil, err
	}

	return b.Bytes(), nil
}
