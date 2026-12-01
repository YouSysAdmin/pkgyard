package arch

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"fmt"
	"io"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/yousysadmin/pkgyard/internal/pkgformat"
)

var _ pkgformat.DetachedSigner = Format{}

// archAny is the architecture of a package that runs anywhere, listed in every architecture's database.
const archAny = "any"

// SignDetached signs the package file as pacman checks it, the signature kept for the database's %PGPSIG% and
// served as the file's .sig.
func (Format) SignDetached(r io.Reader, m *pkgformat.Meta, signer pkgformat.Signer) error {
	sig, err := signer.DetachSignReader(r)
	if err != nil {
		return err
	}

	m.Fields[pkgformat.FieldDetachedSig] = base64.StdEncoding.EncodeToString(sig)

	return nil
}

// Index builds the repository's databases, one per architecture at <arch>/<repo>.db and <arch>/<repo>.files, each
// with its .tar.gz name too and a signature, listing the newest version of every package of the architecture and
// of any. pacman's section for the repository is named as the repository is.
func (Format) Index(in pkgformat.IndexInput) ([]pkgformat.File, error) {
	arches := pkgformat.IndexArches(in.Packages, in.Arches, archAny)

	var files []pkgformat.File
	for _, arch := range arches {
		newest := map[string]pkgformat.IndexPackage{}
		for _, p := range in.Packages {
			if p.Arch != arch && p.Arch != archAny {
				continue
			}

			if cur, ok := newest[p.Name]; !ok || VerCmp(p.Version, cur.Version) > 0 {
				newest[p.Name] = p
			}
		}

		list := make([]pkgformat.IndexPackage, 0, len(newest))
		for _, p := range newest {
			list = append(list, p)
		}

		slices.SortFunc(list, func(a, b pkgformat.IndexPackage) int { return strings.Compare(a.Name, b.Name) })

		for _, kind := range []struct {
			ext   string
			files bool
		}{{".db", false}, {".files", true}} {
			db, err := database(list, kind.files, in.Now)
			if err != nil {
				return nil, err
			}

			sig, err := in.Signer.DetachSignBinary(db)
			if err != nil {
				return nil, fmt.Errorf("signing %s%s: %w", in.Repo, kind.ext, err)
			}

			base := arch + "/" + in.Repo + kind.ext
			files = append(files,
				pkgformat.File{Path: base, Data: db},
				pkgformat.File{Path: base + ".sig", Data: sig},
				pkgformat.File{Path: base + ".tar.gz", Data: db},
				pkgformat.File{Path: base + ".tar.gz.sig", Data: sig},
			)
		}
	}

	return files, nil
}

// database is a gzipped tar of a directory per package, name-version, holding desc and, for the files database,
// files.
func database(list []pkgformat.IndexPackage, withFiles bool, now time.Time) ([]byte, error) {
	var b bytes.Buffer
	gz, err := gzip.NewWriterLevel(&b, gzip.BestCompression)
	if err != nil {
		return nil, err
	}

	tw := tar.NewWriter(gz)
	for _, p := range list {
		dir := p.Name + "-" + p.Version + "/"
		if err := tw.WriteHeader(&tar.Header{Name: dir, Typeflag: tar.TypeDir, Mode: 0o755, ModTime: now}); err != nil {
			return nil, err
		}

		entries := map[string][]byte{"desc": desc(p)}
		if withFiles {
			entries["files"] = fileList(p)
		}

		for _, name := range []string{"desc", "files"} {
			data, ok := entries[name]
			if !ok {
				continue
			}

			h := &tar.Header{Name: dir + name, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(data)), ModTime: now}
			if err := tw.WriteHeader(h); err != nil {
				return nil, err
			}

			if _, err := tw.Write(data); err != nil {
				return nil, err
			}
		}
	}

	if err := tw.Close(); err != nil {
		return nil, err
	}

	if err := gz.Close(); err != nil {
		return nil, err
	}

	return b.Bytes(), nil
}

// descFields are the .PKGINFO keys a desc carries, in repo-add's order, after the ones the index writes itself.
var descFields = []struct{ section, key string }{
	{"URL", "url"}, {"LICENSE", "license"}, {"ARCH", "arch"}, {"BUILDDATE", "builddate"}, {"PACKAGER", "packager"},
	{"REPLACES", "replaces"}, {"CONFLICTS", "conflict"}, {"PROVIDES", "provides"}, {"DEPENDS", "depend"},
	{"OPTDEPENDS", "optdepend"}, {"MAKEDEPENDS", "makedepend"}, {"CHECKDEPENDS", "checkdepend"},
}

// desc is a package's database entry: %SECTION% then its values a line each, sections apart by a blank line.
func desc(p pkgformat.IndexPackage) []byte {
	info := infoOf(p)
	var b strings.Builder
	section := func(name string, values ...string) {
		var kept []string
		for _, v := range values {
			if v != "" {
				kept = append(kept, v)
			}
		}

		if len(kept) == 0 {
			return
		}

		fmt.Fprintf(&b, "%%%s%%\n%s\n\n", name, strings.Join(kept, "\n"))
	}

	section("FILENAME", path.Base(p.Path))
	section("NAME", p.Name)
	section("BASE", info["pkgbase"]...)
	section("VERSION", p.Version)
	section("DESC", info["pkgdesc"]...)
	section("GROUPS", info["group"]...)
	section("CSIZE", strconv.FormatInt(p.Size, 10))
	section("ISIZE", info["size"]...)
	section("MD5SUM", p.MD5)
	section("SHA256SUM", p.SHA256)
	if sig, _ := p.Fields[pkgformat.FieldDetachedSig].(string); sig != "" {
		section("PGPSIG", sig)
	}

	for _, f := range descFields {
		section(f.section, info[f.key]...)
	}

	return []byte(b.String())
}

func fileList(p pkgformat.IndexPackage) []byte {
	files := pkgformat.Strings(p.Fields[FieldFiles])
	if len(files) == 0 {
		return nil
	}

	return []byte("%FILES%\n" + strings.Join(files, "\n") + "\n")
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
