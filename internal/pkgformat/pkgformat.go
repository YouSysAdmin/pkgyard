// Package pkgformat describes a kind of package repository: apt, rpm, pacman or apk. Every kind does the same few
// things, read what an uploaded file is, say where it goes and where it is served, and build the index its clients
// read, and Format is that contract. What only some do, sign a package, is an interface of its own beside it. The
// implementations live in the subpackages, internal/pkgformat/formats holds them all.
//
// A repository holds packages in places named by a dist and a component, two words whose meaning is the format's:
// an apt suite and its component, an rpm release, an apk branch and its repository. A format that has no use for one
// of them takes it empty.
package pkgformat

import (
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
)

// Format is one kind of repository.
type Format interface {
	// Name is the format's word in the API and the database: apt, rpm, arch or apk.
	Name() string

	// Target checks where a package is put and fills in a default the format has, a component of main for one.
	Target(dist, component string) (Target, error)

	// Parse reads the metadata of an uploaded file. The reader is the whole file from its first byte. A file that
	// is not a package of this format is ErrNotPackage, wrapped with the reason.
	Parse(r io.Reader) (*Meta, error)

	// Path is where the file of a package is served, relative to the repository's root, and the key it is stored
	// under. Two packages of one repository never share a path.
	Path(t Target, m *Meta) string

	// Alias maps a requested path to the Path a package is stored under when the format serves one file in several
	// places, a package of every architecture from each architecture's directory. Empty for no other path.
	Alias(path string) string

	// ArchFor is the format's word for one of CommonArches, empty when the format has no such architecture.
	ArchFor(common string) string

	// AnyArch is the format's word for a package of every architecture: all, noarch or any.
	AnyArch() string

	// CompareVersions orders two versions of the format's packages as its package manager does: negative when a is
	// older than b, zero when they are equal, positive when a is newer.
	CompareVersions(a, b string) int

	// Index builds the metadata a dist's clients read, an apt Release and its Packages, rpm repodata, a pacman
	// database, an APKINDEX, from every package the dist holds, signed. The publisher serves the files in place of
	// what the dist had, all at once.
	Index(in IndexInput) ([]File, error)
}

// Target is where a package goes in a repository.
type Target struct {
	Dist      string `json:"dist"`
	Component string `json:"component"`
}

// Meta is what a package says about itself.
type Meta struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Arch    string `json:"arch"`

	// Summary is one line about the package, for a list.
	Summary string `json:"summary"`

	// Fields is what the format's index is built from, in the format's own shape, stored as it is and read back by
	// that format alone.
	Fields map[string]any `json:"fields"`
}

// ErrNotPackage is a file that is not a package of the format it was uploaded as.
var ErrNotPackage = errors.New("not a package of this format")

// NotPackage is ErrNotPackage for a format, with what was wrong.
func NotPackage(format, why string, args ...any) error {
	return fmt.Errorf("%w: %s: %s", ErrNotPackage, format, fmt.Sprintf(why, args...))
}

// word is what a dist or a component may be: it is a path segment, so no slash, no dot segment and no space.
var word = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,63}$`)

// ValidWord reports whether s may be a dist or a component.
func ValidWord(s string) bool { return word.MatchString(s) }

// filePart is what a package's name, version and architecture may hold: they are parts of a file name, and the
// versions of every format put ~ and ^ in them.
var filePart = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+~^-]{0,127}$`)

// ValidFilePart reports whether s may be part of a package's file name.
func ValidFilePart(s string) bool { return filePart.MatchString(s) }

// CheckTarget is Target for the common shapes: a dist that is required or must stay empty, a component that is
// required with a default or must stay empty. An empty default refuses a component.
func CheckTarget(format, dist, component string, needDist bool, defaultComponent string) (Target, error) {
	dist, component = strings.TrimSpace(dist), strings.TrimSpace(component)
	switch {
	case needDist && dist == "":
		return Target{}, fmt.Errorf("%s needs a dist", format)
	case !needDist && dist != "":
		return Target{}, fmt.Errorf("%s takes no dist", format)
	case dist != "" && !ValidWord(dist):
		return Target{}, fmt.Errorf("dist %q is not a word of letters, digits and . _ + -", dist)
	}

	switch {
	case defaultComponent == "" && component != "":
		return Target{}, fmt.Errorf("%s takes no component", format)
	case component == "":
		component = defaultComponent
	case !ValidWord(component):
		return Target{}, fmt.Errorf("component %q is not a word of letters, digits and . _ + -", component)
	}

	return Target{Dist: dist, Component: component}, nil
}

// Strings reads a list of strings out of Fields, which holds one as []string when the format put it there and as
// []any once it was stored and read back.
func Strings(v any) []string {
	switch l := v.(type) {
	case []string:
		return l
	case []any:
		out := make([]string, 0, len(l))
		for _, s := range l {
			if str, ok := s.(string); ok {
				out = append(out, str)
			}
		}

		return out
	}

	return nil
}

// StringLists reads a map of string lists out of Fields, which holds one as map[string][]string when the format
// put it there and as map[string]any once it was stored and read back.
func StringLists(v any) map[string][]string {
	switch m := v.(type) {
	case map[string][]string:
		return m
	case map[string]any:
		out := make(map[string][]string, len(m))
		for k, l := range m {
			out[k] = Strings(l)
		}

		return out
	}

	return map[string][]string{}
}

// First is the first value of key in m, empty for none.
func First(m map[string][]string, key string) string {
	if v := m[key]; len(v) > 0 {
		return v[0]
	}

	return ""
}

// ReadKeyValues reads a file of key = value lines, a key repeated for each of its values, # for comments, as
// pacman and apk write .PKGINFO. A file past limit bytes is refused as not a package of format.
func ReadKeyValues(format, name string, r io.Reader, limit int) (map[string][]string, error) {
	data, err := io.ReadAll(io.LimitReader(r, int64(limit)+1))
	if err != nil {
		return nil, NotPackage(format, "%s: %v", name, err)
	}

	if len(data) > limit {
		return nil, NotPackage(format, "%s larger than %d bytes", name, limit)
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

// CommonArches are the words a repository names its architectures with, Debian's, each format says them its own way
// (ArchFor).
var CommonArches = []string{"amd64", "arm64", "armel", "armhf", "i386", "loong64", "ppc64el", "riscv64", "s390x"}

// DefaultArches are the architectures a repository serves when it names none.
var DefaultArches = []string{"amd64", "arm64"}

// ArchTable is ArchFor over a format's table, a common word it lacks is the same word.
func ArchTable(table map[string]string, common string) string {
	if a, ok := table[common]; ok {
		return a
	}

	return common
}
