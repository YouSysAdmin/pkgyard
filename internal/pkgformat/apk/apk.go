// Package apk is the Alpine repository format: .apk packages per branch, repository and architecture, served to apk
// beside each architecture's APKINDEX.
package apk

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"crypto/sha1" //nolint:gosec // apk names a package by the SHA1 of its control segment, its format not a choice.
	"encoding/base64"
	"errors"
	"hash"
	"io"
	"path"
	"strings"

	"github.com/yousysadmin/pkgyard/internal/pkgformat"
)

// Name is the format's word.
const Name = "apk"

// The keys of Meta.Fields.
const (
	// FieldInfo is .PKGINFO, every key with its values in order.
	FieldInfo = "pkginfo"

	// FieldChecksum is the APKINDEX C: value, Q1 and the base64 SHA1 of the control segment as it is compressed.
	FieldChecksum = "checksum"
)

// maxInfo bounds .PKGINFO, maxSegments the gzip streams looked at before the control one.
const (
	maxInfo     = 1 << 20
	maxSegments = 3
)

// Format is the apk format. A dist is a branch, v3.20 or edge, a component a repository, main when none is given.
type Format struct{}

// Name is apk.
func (Format) Name() string { return Name }

// Target needs a branch and takes a repository, main when none is given.
func (Format) Target(dist, component string) (pkgformat.Target, error) {
	return pkgformat.CheckTarget(Name, dist, component, true, "main")
}

// Path is v3.20/main/x86_64/nginx-1.24.0-r0.apk, the layout of /etc/apk/repositories naming .../v3.20/main. A noarch
// package lives under noarch and is served from every architecture's directory, see Alias.
func (Format) Path(t pkgformat.Target, m *pkgformat.Meta) string {
	return path.Join(t.Dist, t.Component, m.Arch, FileName(m))
}

// ArchFor is the architecture apk says for a common word.
func (Format) ArchFor(common string) string { return pkgformat.ArchTable(arches, common) }

var arches = map[string]string{"amd64": "x86_64", "arm64": "aarch64", "armel": "armhf", "armhf": "armv7",
	"i386": "x86", "loong64": "loongarch64", "ppc64el": "ppc64le"}

// AnyArch is noarch.
func (Format) AnyArch() string { return archNoarch }

// Alias looks for a file requested from an architecture's directory under noarch, the name of an apk does not say
// its architecture.
func (Format) Alias(p string) string {
	parts := strings.Split(p, "/")
	if len(parts) != 4 || parts[2] == "noarch" || !strings.HasSuffix(parts[3], ".apk") {
		return ""
	}

	parts[2] = "noarch"

	return strings.Join(parts, "/")
}

// FileName is name-version.apk.
func FileName(m *pkgformat.Meta) string { return m.Name + "-" + m.Version + ".apk" }

// Parse reads the package's gzip segments, a signature one first when it is signed, until the control segment with
// .PKGINFO, whose compressed bytes are hashed for the index.
func (Format) Parse(r io.Reader) (*pkgformat.Meta, error) {
	cr := &countingReader{r: bufio.NewReader(r), h: sha1.New()} //nolint:gosec // see the import.
	var z *gzip.Reader
	for range maxSegments {
		cr.h.Reset()
		var err error
		if z == nil {
			z, err = gzip.NewReader(cr)
		} else {
			err = z.Reset(cr)
		}

		if err != nil {
			return nil, pkgformat.NotPackage(Name, "no control segment: %v", err)
		}

		z.Multistream(false)

		info, err := segment(z)
		if err != nil {
			return nil, err
		}

		if info != nil {
			return metaOf(info, "Q1"+base64.StdEncoding.EncodeToString(cr.h.Sum(nil)))
		}
	}

	return nil, pkgformat.NotPackage(Name, "no .PKGINFO in the first %d segments", maxSegments)
}

// segment reads one gzip segment to its end and returns its .PKGINFO, nil for a segment without one.
func segment(z *gzip.Reader) (map[string][]string, error) {
	var info map[string][]string
	tr := tar.NewReader(z)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}

		if err != nil {
			return nil, pkgformat.NotPackage(Name, "tar: %v", err)
		}

		if strings.TrimPrefix(h.Name, "./") == ".PKGINFO" {
			if info, err = readInfo(tr); err != nil {
				return nil, err
			}
		}
	}

	// Through the gzip trailer, so the hash covers the whole segment and the next one starts where it should.
	if _, err := io.Copy(io.Discard, z); err != nil {
		return nil, pkgformat.NotPackage(Name, "segment: %v", err)
	}

	return info, nil
}

func metaOf(info map[string][]string, checksum string) (*pkgformat.Meta, error) {
	m := &pkgformat.Meta{
		Name:    first(info, "pkgname"),
		Version: first(info, "pkgver"),
		Arch:    first(info, "arch"),
		Summary: first(info, "pkgdesc"),
		Fields:  map[string]any{FieldInfo: info, FieldChecksum: checksum},
	}

	if m.Name == "" || m.Version == "" || m.Arch == "" {
		return nil, pkgformat.NotPackage(Name, ".PKGINFO lacks pkgname, pkgver or arch")
	}

	for _, s := range []string{m.Name, m.Version, m.Arch} {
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
		if ok {
			key = strings.TrimSpace(key)
			out[key] = append(out[key], strings.TrimSpace(value))
		}
	}

	return out, nil
}

func first(info map[string][]string, key string) string {
	if v := info[key]; len(v) > 0 {
		return v[0]
	}

	return ""
}

// countingReader hands gzip a byte reader, which it then reads without buffering ahead, so every byte it takes
// belongs to the segment it decodes and goes through h.
type countingReader struct {
	r *bufio.Reader
	h hash.Hash
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.h.Write(p[:n])

	return n, err
}

func (c *countingReader) ReadByte() (byte, error) {
	b, err := c.r.ReadByte()
	if err == nil {
		c.h.Write([]byte{b})
	}

	return b, err
}
