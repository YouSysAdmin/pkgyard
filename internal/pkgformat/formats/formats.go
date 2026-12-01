// Package formats holds every repository format, by name.
package formats

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/yousysadmin/pkgyard/internal/pkgformat"
	"github.com/yousysadmin/pkgyard/internal/pkgformat/apk"
	"github.com/yousysadmin/pkgyard/internal/pkgformat/arch"
	"github.com/yousysadmin/pkgyard/internal/pkgformat/deb"
	"github.com/yousysadmin/pkgyard/internal/pkgformat/rpm"
)

var all = map[string]pkgformat.Format{
	deb.Name:  deb.Format{},
	rpm.Name:  rpm.Format{},
	arch.Name: arch.Format{},
	apk.Name:  apk.Format{},
}

// Get is the format of a name, false for none.
func Get(name string) (pkgformat.Format, bool) {
	f, ok := all[name]

	return f, ok
}

// Names lists the formats, sorted.
func Names() []string {
	out := make([]string, 0, len(all))
	for n := range all {
		out = append(out, n)
	}

	slices.Sort(out)

	return out
}

// Detect is the format a package file is of, and what it says, the one format whose parser takes it. open gives the
// file from its start each time. A file none takes, or two that cannot be told apart, is pkgformat.ErrNotPackage.
func Detect(open func() io.Reader) (pkgformat.Format, *pkgformat.Meta, error) {
	var found pkgformat.Format
	var meta *pkgformat.Meta
	for _, name := range Names() {
		f := all[name]
		m, err := f.Parse(open())
		if errors.Is(err, pkgformat.ErrNotPackage) {
			continue
		}

		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", name, err)
		}

		switch {
		case found == nil:
		case beats(found.Name(), name):
			continue
		case !beats(name, found.Name()):
			return nil, nil, notPackage(fmt.Sprintf("the file reads as %s and as %s, upload it with its format named",
				found.Name(), name))
		}

		found, meta = f, m
	}

	if found == nil {
		return nil, nil, notPackage("not a package of " + strings.Join(Names(), ", "))
	}

	return found, meta, nil
}

// beats reports whether a format wins over another that reads the same file: a pacman package compressed with gzip
// reads as apk too, apk's packages have no .MTREE, pacman's must.
func beats(a, b string) bool { return a == arch.Name && b == apk.Name }

// notPackageError is pkgformat.ErrNotPackage with a message of its own.
type notPackageError string

func (e notPackageError) Error() string { return string(e) }

func (notPackageError) Is(target error) bool { return target == pkgformat.ErrNotPackage }

func notPackage(msg string) error { return notPackageError(msg) }
