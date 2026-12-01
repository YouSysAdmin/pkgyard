package apk

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto"
	"crypto/sha1" //nolint:gosec // abuild signs an index over the SHA1 of its compressed segment, the format's choice.
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/yousysadmin/pkgyard/internal/pkgformat"
)

var _ pkgformat.RSAIndexer = Format{}

// NeedsRSA marks the format as signed with an RSA key, abuild's.
func (Format) NeedsRSA() {}

// archNoarch is the architecture of a package that runs anywhere, listed in every architecture's index.
const archNoarch = "noarch"

// indexFields are the .PKGINFO keys an APKINDEX entry carries and the letter it writes each under, after the ones
// the index writes itself. A list is joined by spaces.
var indexFields = []struct{ letter, key string }{
	{"I", "size"}, {"T", "pkgdesc"}, {"U", "url"}, {"L", "license"}, {"o", "origin"}, {"m", "maintainer"},
	{"t", "builddate"}, {"c", "commit"}, {"k", "provider_priority"}, {"D", "depend"}, {"p", "provides"},
	{"i", "install_if"},
}

// Index builds an APKINDEX.tar.gz for every repository and architecture of the branch, at
// <dist>/<component>/<arch>/APKINDEX.tar.gz, signed with the repository key's RSA half as abuild-sign does: a first
// gzip segment holding the signature, then the one holding APKINDEX and DESCRIPTION. A noarch package is listed in
// every architecture's index.
func (Format) Index(in pkgformat.IndexInput) ([]pkgformat.File, error) {
	components := map[string][]pkgformat.IndexPackage{}
	for _, p := range in.Packages {
		components[p.Component] = append(components[p.Component], p)
	}

	var files []pkgformat.File
	for _, comp := range slices.Sorted(maps.Keys(components)) {
		pkgs := components[comp]
		arches := pkgformat.IndexArches(pkgs, in.Arches, archNoarch)
		for _, arch := range arches {
			var list []pkgformat.IndexPackage
			for _, p := range pkgs {
				if p.Arch == arch || p.Arch == archNoarch {
					list = append(list, p)
				}
			}

			slices.SortFunc(list, func(a, b pkgformat.IndexPackage) int {
				return strings.Compare(a.Name+"\x00"+a.Version, b.Name+"\x00"+b.Version)
			})

			desc := fmt.Sprintf("%s %s %s/%s", in.Origin, in.Repo, in.Dist, comp)
			data, err := signedIndex(apkindex(list), desc, in.Signer, in.Now)
			if err != nil {
				return nil, err
			}

			files = append(files, pkgformat.File{Path: path.Join(in.Dist, comp, arch, "APKINDEX.tar.gz"), Data: data})
		}
	}

	return files, nil
}

// apkindex is the APKINDEX text: an entry per package, letter:value lines, entries apart by a blank line.
func apkindex(list []pkgformat.IndexPackage) []byte {
	var b bytes.Buffer
	for _, p := range list {
		info := infoOf(p)
		checksum, _ := p.Fields[FieldChecksum].(string)
		fmt.Fprintf(&b, "C:%s\nP:%s\nV:%s\nA:%s\nS:%d\n", checksum, p.Name, p.Version, p.Arch, p.Size)
		for _, f := range indexFields {
			if v := strings.Join(info[f.key], " "); v != "" {
				fmt.Fprintf(&b, "%s:%s\n", f.letter, v)
			}
		}

		b.WriteString("\n")
	}

	return b.Bytes()
}

// signedIndex is the APKINDEX.tar.gz: the signature segment, then the index segment it signs.
func signedIndex(index []byte, description string, signer pkgformat.Signer, now time.Time) ([]byte, error) {
	body, err := gzipTar([]tarFile{{"DESCRIPTION", []byte(description)}, {"APKINDEX", index}}, true, now)
	if err != nil {
		return nil, err
	}

	digest := sha1.Sum(body) //nolint:gosec // see the import.
	sig, err := signer.SignPKCS1(crypto.SHA1, digest[:])
	if err != nil {
		return nil, fmt.Errorf("signing the APKINDEX: %w", err)
	}

	head, err := gzipTar([]tarFile{{".SIGN.RSA." + signer.RSAKeyName(), sig}}, false, now)
	if err != nil {
		return nil, err
	}

	return append(head, body...), nil
}

type tarFile struct {
	name string
	data []byte
}

// gzipTar is a gzip stream of a tar of files. Without end the tar has no end-of-archive blocks, so the stream goes
// on into the next segment as abuild-tar --cut leaves it.
func gzipTar(files []tarFile, end bool, now time.Time) ([]byte, error) {
	var t bytes.Buffer
	tw := tar.NewWriter(&t)
	for _, f := range files {
		h := &tar.Header{Name: f.name, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(f.data)), ModTime: now,
			Format: tar.FormatUSTAR}
		if err := tw.WriteHeader(h); err != nil {
			return nil, err
		}

		if _, err := tw.Write(f.data); err != nil {
			return nil, err
		}
	}

	if end {
		if err := tw.Close(); err != nil {
			return nil, err
		}
	} else if err := tw.Flush(); err != nil {
		return nil, err
	}

	var b bytes.Buffer
	gz, err := gzip.NewWriterLevel(&b, gzip.BestCompression)
	if err != nil {
		return nil, err
	}

	if _, err := gz.Write(t.Bytes()); err != nil {
		return nil, err
	}

	if err := gz.Close(); err != nil {
		return nil, err
	}

	return b.Bytes(), nil
}

// infoOf reads .PKGINFO back out of the fields, a map of lists however it was carried.
func infoOf(p pkgformat.IndexPackage) map[string][]string {
	out := map[string][]string{}
	switch m := p.Fields[FieldInfo].(type) {
	case map[string][]string:
		return m
	case map[string]any:
		for k, v := range m {
			out[k] = pkgformat.Strings(v)
		}
	}

	return out
}
