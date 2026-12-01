// Package arch is the pacman repository format: .pkg.tar.zst (or .xz, .gz) packages per architecture, served to
// pacman beside the repository's .db and .files.
package arch

import (
	"archive/tar"
	"bufio"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"

	"github.com/yousysadmin/pkgyard/internal/pkgformat"
)

// Name is the format's word.
const Name = "arch"

// The keys of Meta.Fields.
const (
	// FieldInfo is .PKGINFO, every key with its values in order.
	FieldInfo = "pkginfo"

	// FieldFiles is every path the package installs, a directory with its trailing slash, as the .files db lists them.
	FieldFiles = "files"

	// FieldExt is the compression extension of the file, .zst, .xz or .gz, which its name keeps.
	FieldExt = "ext"
)

// maxInfo bounds .PKGINFO, maxFiles the paths kept, maxPath one path (Linux's PATH_MAX) and maxPathBytes them all,
// so what a parse keeps is bounded whatever names the archive's headers carry.
const (
	maxInfo      = 1 << 20
	maxFiles     = 200000
	maxPath      = 4096
	maxPathBytes = 64 << 20
)

// Format is the pacman format. A repository is one pacman repository, so there is no dist and no component.
type Format struct{}

// Name is arch.
func (Format) Name() string { return Name }

// Target takes neither a dist nor a component.
func (Format) Target(dist, component string) (pkgformat.Target, error) {
	return pkgformat.CheckTarget(Name, dist, component, false, "")
}

// Path is x86_64/nginx-1.24.0-1-x86_64.pkg.tar.zst, pacman's Server being the repository URL with $arch. A package of
// arch any lives under any and is served from every architecture's directory, see Alias.
func (Format) Path(_ pkgformat.Target, m *pkgformat.Meta) string {
	return path.Join(m.Arch, FileName(m))
}

// ArchFor is the architecture pacman says for a common word, as Arch Linux and its ports name them.
func (Format) ArchFor(common string) string { return pkgformat.ArchTable(arches, common) }

var arches = map[string]string{"amd64": "x86_64", "arm64": "aarch64", "armel": "arm", "armhf": "armv7h",
	"i386": "i686", "ppc64el": "powerpc64le"}

// AnyArch is any.
func (Format) AnyArch() string { return archAny }

// Alias serves x86_64/x-1-1-any.pkg.tar.zst from any/x-1-1-any.pkg.tar.zst.
func (Format) Alias(p string) string {
	dir, file, ok := strings.Cut(p, "/")
	if !ok || dir == "any" || strings.Contains(file, "/") || !strings.Contains(file, "-any.pkg.tar") {
		return ""
	}

	return "any/" + file
}

// FileName is name-version-arch.pkg.tar plus the compression the package came with.
func FileName(m *pkgformat.Meta) string {
	ext, _ := m.Fields[FieldExt].(string)

	return fmt.Sprintf("%s-%s-%s.pkg.tar%s", m.Name, m.Version, m.Arch, ext)
}

// Parse reads .PKGINFO and the list of paths out of the package's tarball.
func (Format) Parse(r io.Reader) (*pkgformat.Meta, error) {
	br := bufio.NewReader(r)
	head, _ := br.Peek(6)
	ext := ""
	switch {
	case strings.HasPrefix(string(head), "\x28\xb5\x2f\xfd"):
		ext = ".zst"
	case strings.HasPrefix(string(head), "\xfd7zXZ\x00"):
		ext = ".xz"
	case strings.HasPrefix(string(head), "\x1f\x8b"):
		ext = ".gz"
	}

	dr, err := pkgformat.Decompress(br)
	if err != nil {
		return nil, pkgformat.NotPackage(Name, "%v", err)
	}

	defer func() { _ = dr.Close() }()

	var info map[string][]string
	mtree := false
	files := []string{}
	kept := 0
	tr := tar.NewReader(dr)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}

		if err != nil {
			return nil, pkgformat.NotPackage(Name, "tar: %v", err)
		}

		name := strings.TrimPrefix(h.Name, "./")
		switch {
		case name == ".PKGINFO":
			if info, err = readInfo(tr); err != nil {
				return nil, err
			}
		case name == ".MTREE":
			mtree = true
		case strings.HasPrefix(name, "."):
			// .MTREE, .BUILDINFO, .INSTALL and the like are the package's own, not installed files.
		case len(files) < maxFiles:
			if len(name) > maxPath {
				return nil, pkgformat.NotPackage(Name, "a path longer than %d bytes", maxPath)
			}

			if kept += len(name); kept > maxPathBytes {
				return nil, pkgformat.NotPackage(Name, "paths over %d bytes in all", maxPathBytes)
			}

			if h.Typeflag == tar.TypeDir && !strings.HasSuffix(name, "/") {
				name += "/"
			}

			files = append(files, name)
		}
	}

	// makepkg and every other builder write .MTREE, pacman checks the files against it. An apk has a .PKGINFO
	// of the same shape and no .MTREE.
	if info == nil || !mtree {
		return nil, pkgformat.NotPackage(Name, "no .PKGINFO or no .MTREE")
	}

	m := &pkgformat.Meta{
		Name:    first(info, "pkgname"),
		Version: first(info, "pkgver"),
		Arch:    first(info, "arch"),
		Summary: first(info, "pkgdesc"),
		Fields:  map[string]any{FieldInfo: info, FieldFiles: files, FieldExt: ext},
	}

	if m.Name == "" || m.Version == "" || m.Arch == "" {
		return nil, pkgformat.NotPackage(Name, ".PKGINFO lacks pkgname, pkgver or arch")
	}

	if !strings.Contains(m.Version, "-") {
		return nil, pkgformat.NotPackage(Name, "pkgver %q has no -pkgrel", m.Version)
	}

	// An epoch is written as 1:2.0-1 in the file name too, so ':' is the one character beyond a file part.
	for _, s := range []string{m.Name, strings.ReplaceAll(m.Version, ":", "."), m.Arch} {
		if !pkgformat.ValidFilePart(s) {
			return nil, pkgformat.NotPackage(Name, "%q has characters a file name cannot", s)
		}
	}

	return m, nil
}

// readInfo reads .PKGINFO: key = value lines, a key repeated for each of its values, # for comments.
func readInfo(r io.Reader) (map[string][]string, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxInfo+1))
	if err != nil {
		return nil, pkgformat.NotPackage(Name, ".PKGINFO: %v", err)
	}

	if len(data) > maxInfo {
		return nil, pkgformat.NotPackage(Name, ".PKGINFO larger than %d bytes", maxInfo)
	}

	out := map[string][]string{}
	for line := range strings.SplitSeq(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}

		key = strings.TrimSpace(key)
		out[key] = append(out[key], strings.TrimSpace(value))
	}

	return out, nil
}

func first(info map[string][]string, key string) string {
	if v := info[key]; len(v) > 0 {
		return v[0]
	}

	return ""
}
