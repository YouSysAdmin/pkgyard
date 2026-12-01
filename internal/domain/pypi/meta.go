package pypi

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"net/textproto"
	"path"
	"regexp"
	"strings"

	"github.com/yousysadmin/pkgyard/internal/core/limitio"
	"github.com/yousysadmin/pkgyard/internal/domain/mirror"
)

// ErrNotDist is a file that is not a wheel or an sdist, or one whose metadata does not name it.
var ErrNotDist = errors.New("not a Python distribution")

// metadataLimit bounds the metadata read out of a distribution.
const metadataLimit = 4 << 20

// Dist is what the index needs of an uploaded distribution: its project, normalized and as written, its version,
// the tags it is for (source for an sdist), and its metadata file, a wheel's METADATA served beside it (PEP 658).
type Dist struct {
	Name           string
	Project        string
	Version        string
	Tags           string
	Summary        string
	RequiresPython string
	Metadata       []byte
}

// wheelName is name-version(-build)?-python-abi-platform.whl, each part without a dash.
var wheelName = regexp.MustCompile(`^([^-]+)-([^-]+)(?:-(\d[^-]*))?-([^-]+)-([^-]+)-([^-]+)\.whl$`)

// sdistSuffixes are the archives an sdist comes in.
var sdistSuffixes = []string{".tar.gz", ".zip"}

// Read reads a distribution's metadata, the file named filename, of size bytes: a wheel's METADATA, an sdist's
// PKG-INFO. The name and version in it must be the file name's.
func Read(filename string, r io.ReaderAt, size int64) (*Dist, error) {
	if !mirror.PyPIFile.MatchString(filename) {
		return nil, fmt.Errorf("%w: %q is not a distribution's file name", ErrNotDist, filename)
	}

	var name, version, tags string
	var meta []byte
	var err error
	if m := wheelName.FindStringSubmatch(filename); m != nil {
		name, version, tags = m[1], m[2], m[4]+"-"+m[5]+"-"+m[6]
		if m[3] != "" {
			tags = m[3] + "-" + tags
		}

		meta, err = fromZip(r, size, func(p string) bool {
			dir, file := path.Split(p)

			return file == "METADATA" && strings.Count(dir, "/") == 1 && strings.HasSuffix(dir, ".dist-info/")
		})
	} else {
		base, ok := "", false
		for _, suffix := range sdistSuffixes {
			if base, ok = strings.CutSuffix(filename, suffix); ok {
				break
			}
		}

		before, after, found := strings.CutLast(base, "-")
		if !ok || !found || before == "" {
			return nil, fmt.Errorf("%w: %s is neither a wheel nor an sdist, name-version.tar.gz", ErrNotDist,
				filename)
		}

		name, version, tags = before, after, "source"
		pkgInfo := func(p string) bool {
			dir, file := path.Split(p)

			return file == "PKG-INFO" && strings.Count(dir, "/") == 1
		}
		if strings.HasSuffix(filename, ".zip") {
			meta, err = fromZip(r, size, pkgInfo)
		} else {
			meta, err = fromTarGz(io.NewSectionReader(r, 0, size), pkgInfo)
		}
	}

	if err != nil {
		return nil, err
	}

	d, err := parseMetadata(meta)
	if err != nil {
		return nil, err
	}

	if mirror.PyPINormalize(d.Project) != mirror.PyPINormalize(name) || !sameVersion(d.Version, version) {
		return nil, fmt.Errorf("%w: the metadata names %s %s, the file %s %s", ErrNotDist, d.Project, d.Version,
			name, version)
	}

	d.Name, d.Tags = mirror.PyPINormalize(d.Project), tags
	if !mirror.PyPIName.MatchString(d.Name) {
		return nil, fmt.Errorf("%w: %q is not a project name", ErrNotDist, d.Project)
	}

	if tags != "source" {
		d.Metadata = meta
	}

	return d, nil
}

// sameVersion compares a version as the metadata and the file name write it, the file's with _ for -.
func sameVersion(meta, file string) bool {
	norm := func(v string) string { return strings.ToLower(strings.ReplaceAll(v, "-", "_")) }

	return norm(meta) == norm(file)
}

func fromZip(r io.ReaderAt, size int64, want func(string) bool) ([]byte, error) {
	z, err := zip.NewReader(r, size)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNotDist, err)
	}

	for _, f := range z.File {
		if !want(f.Name) {
			continue
		}

		rc, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrNotDist, err)
		}

		defer func() { _ = rc.Close() }()

		return readMeta(rc)
	}

	return nil, fmt.Errorf("%w: no metadata in it", ErrNotDist)
}

func fromTarGz(r io.Reader, want func(string) bool) ([]byte, error) {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNotDist, err)
	}

	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("%w: no PKG-INFO in it", ErrNotDist)
		}

		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrNotDist, err)
		}

		if h.Typeflag == tar.TypeReg && want(h.Name) {
			return readMeta(tr)
		}
	}
}

func readMeta(r io.Reader) ([]byte, error) {
	data, err := limitio.ReadAll(r, metadataLimit)
	if err != nil {
		return nil, fmt.Errorf("%w: the metadata: %w", ErrNotDist, err)
	}

	return data, nil
}

// parseMetadata reads the headers of a metadata file, the core metadata's email header form.
func parseMetadata(data []byte) (*Dist, error) {
	h, err := textproto.NewReader(bufio.NewReader(bytes.NewReader(data))).ReadMIMEHeader()
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: the metadata: %w", ErrNotDist, err)
	}

	d := &Dist{Project: strings.TrimSpace(h.Get("Name")), Version: strings.TrimSpace(h.Get("Version")),
		Summary: strings.TrimSpace(h.Get("Summary")), RequiresPython: strings.TrimSpace(h.Get("Requires-Python"))}
	if d.Project == "" || d.Version == "" {
		return nil, fmt.Errorf("%w: the metadata names no project or version", ErrNotDist)
	}

	return d, nil
}
