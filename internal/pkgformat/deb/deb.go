// Package deb is the apt repository format: .deb packages in a pool, served to apt by suite and component.
package deb

import (
	"archive/tar"
	"bufio"
	"errors"
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"

	"github.com/yousysadmin/pkgyard/internal/pkgformat"
)

// Name is the format's word.
const Name = "apt"

// FieldControl is the key of Meta.Fields holding the package's control paragraph as the package wrote it.
const FieldControl = "control"

// maxControl bounds the control file read into memory.
const maxControl = 1 << 20

// Format is the apt format. A dist is a suite, bookworm or stable, a component defaults to main.
type Format struct{}

// Name is apt.
func (Format) Name() string { return Name }

// Target needs a suite and takes a component, main when none is given.
func (Format) Target(dist, component string) (pkgformat.Target, error) {
	return pkgformat.CheckTarget(Name, dist, component, true, "main")
}

// Path is the pool path apt and the tools around it expect: pool/main/n/nginx/nginx_1.24.0-1_amd64.deb, lib packages
// under a four letter prefix. The epoch is not in a file name.
func (Format) Path(t pkgformat.Target, m *pkgformat.Meta) string {
	prefix := m.Name[:1]
	if strings.HasPrefix(m.Name, "lib") && len(m.Name) > 3 {
		prefix = m.Name[:4]
	}

	return path.Join("pool", t.Component, prefix, m.Name, FileName(m))
}

// ArchFor is the common word itself, it is Debian's.
func (Format) ArchFor(common string) string { return common }

// AnyArch is all.
func (Format) AnyArch() string { return archAll }

// Alias is empty: an all package is listed in every architecture's index and served from its one pool path.
func (Format) Alias(string) string { return "" }

// FileName is the canonical name of a package's file.
func FileName(m *pkgformat.Meta) string {
	return fmt.Sprintf("%s_%s_%s.deb", m.Name, StripEpoch(m.Version), m.Arch)
}

// StripEpoch is a version without its epoch, 1:2.3-1 is 2.3-1.
func StripEpoch(v string) string {
	if _, after, ok := strings.Cut(v, ":"); ok {
		return after
	}

	return v
}

// Parse reads the control paragraph out of a .deb: an ar archive whose control.tar member, compressed with gzip, xz
// or zstd or not at all, holds ./control.
func (Format) Parse(r io.Reader) (*pkgformat.Meta, error) {
	br := bufio.NewReader(r)
	magic := make([]byte, 8)
	if _, err := io.ReadFull(br, magic); err != nil || string(magic) != "!<arch>\n" {
		return nil, pkgformat.NotPackage(Name, "no ar header")
	}

	for {
		name, size, err := arMember(br)
		if errors.Is(err, io.EOF) {
			return nil, pkgformat.NotPackage(Name, "no control.tar member")
		}

		if err != nil {
			return nil, pkgformat.NotPackage(Name, "%v", err)
		}

		if strings.HasPrefix(name, "control.tar") {
			control, err := readControl(io.LimitReader(br, size))
			if err != nil {
				return nil, err
			}

			return metaOf(control)
		}

		// Members are padded to an even length.
		if _, err := br.Discard(int(size + size%2)); err != nil {
			return nil, pkgformat.NotPackage(Name, "member %s is cut short", name)
		}
	}
}

// arMember reads one ar member header: its name, GNU style with a trailing slash or not, and its size.
func arMember(r io.Reader) (string, int64, error) {
	hdr := make([]byte, 60)
	if _, err := io.ReadFull(r, hdr); err != nil {
		if errors.Is(err, io.ErrUnexpectedEOF) {
			return "", 0, errors.New("member header cut short")
		}

		return "", 0, err
	}

	if string(hdr[58:60]) != "`\n" {
		return "", 0, errors.New("member header without its end mark")
	}

	size, err := strconv.ParseInt(strings.TrimSpace(string(hdr[48:58])), 10, 64)
	if err != nil || size < 0 {
		return "", 0, errors.New("member size is not a number")
	}

	return strings.TrimSuffix(strings.TrimSpace(string(hdr[:16])), "/"), size, nil
}

// readControl finds the control file in the control tarball.
func readControl(r io.Reader) (string, error) {
	dr, err := pkgformat.Decompress(r)
	if err != nil {
		return "", pkgformat.NotPackage(Name, "control.tar: %v", err)
	}

	defer func() { _ = dr.Close() }()

	tr := tar.NewReader(dr)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return "", pkgformat.NotPackage(Name, "control.tar holds no control file")
		}

		if err != nil {
			return "", pkgformat.NotPackage(Name, "control.tar: %v", err)
		}

		if path.Clean(h.Name) != "control" || h.Typeflag != tar.TypeReg {
			continue
		}

		data, err := io.ReadAll(io.LimitReader(tr, maxControl+1))
		if err != nil {
			return "", pkgformat.NotPackage(Name, "control: %v", err)
		}

		if len(data) > maxControl {
			return "", pkgformat.NotPackage(Name, "control file larger than %d bytes", maxControl)
		}

		return string(data), nil
	}
}

// metaOf reads the fields the repository needs out of a control paragraph and keeps the paragraph whole.
func metaOf(control string) (*pkgformat.Meta, error) {
	control = strings.TrimSpace(strings.ReplaceAll(control, "\r\n", "\n"))
	fields := ParseParagraph(control)
	m := &pkgformat.Meta{
		Name:    fields["Package"],
		Version: fields["Version"],
		Arch:    fields["Architecture"],
		Fields:  map[string]any{FieldControl: control},
	}

	m.Summary, _, _ = strings.Cut(fields["Description"], "\n")

	switch {
	case m.Name == "" || m.Version == "" || m.Arch == "":
		return nil, pkgformat.NotPackage(Name, "control lacks Package, Version or Architecture")
	case !validName(m.Name) || !pkgformat.ValidFilePart(StripEpoch(m.Version)) || !pkgformat.ValidFilePart(m.Arch):
		return nil, pkgformat.NotPackage(Name, "Package, Version or Architecture has characters a file name cannot")
	}

	return m, nil
}

// validName is a Debian package name: lowercase letters, digits and + - ., two characters or more, starting with a
// letter or a digit, so a name never makes a path of its own such as "..".
func validName(s string) bool {
	if len(s) < 2 || len(s) > 128 {
		return false
	}

	if c := s[0]; (c < 'a' || c > 'z') && (c < '0' || c > '9') {
		return false
	}

	for _, c := range s {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '+' && c != '-' && c != '.' {
			return false
		}
	}

	return true
}

// ParseParagraph reads a deb822 paragraph: Key: value lines, a line starting with a space continuing the field
// before it. A continued value keeps its lines joined by newlines, without the leading space.
func ParseParagraph(s string) map[string]string {
	out := map[string]string{}
	last := ""
	for line := range strings.SplitSeq(s, "\n") {
		if line == "" {
			continue
		}

		if line[0] == ' ' || line[0] == '\t' {
			if last != "" {
				out[last] += "\n" + strings.TrimSpace(line)
			}

			continue
		}

		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}

		last = strings.TrimSpace(key)
		out[last] = strings.TrimSpace(value)
	}

	return out
}
