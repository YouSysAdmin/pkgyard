package npm

import (
	"bytes"
	"encoding/json/jsontext"
	"errors"
	"io"
	"path"
	"strings"
)

// tarballFile is the file name npm gives a version's tarball, what a registry serves it under.
func tarballFile(name, version string) string {
	return path.Base(name) + "-" + version + ".tgz"
}

// versionOf is the version a tarball file name of the package names, false for a file of another name.
func versionOf(name, file string) (string, bool) {
	v, ok := strings.CutPrefix(file, path.Base(name)+"-")
	if !ok {
		return "", false
	}

	return strings.CutSuffix(v, ".tgz")
}

// docFrame is an object or an array being read, and for an object the name its value is under.
type docFrame struct {
	object bool
	name   string
	named  bool
}

// eachTarball copies a package document from r to w, each versions.<v>.dist.tarball passed through fn, the rest as
// it is. It reads token by token, a document of npmjs can be a hundred megabytes.
func eachTarball(r io.Reader, w io.Writer, fn func(version, url string) string) error {
	dec := jsontext.NewDecoder(r, jsontext.AllowDuplicateNames(true), jsontext.AllowInvalidUTF8(true))
	enc := jsontext.NewEncoder(w, jsontext.AllowDuplicateNames(true), jsontext.AllowInvalidUTF8(true))
	var stack []docFrame
	for {
		tok, err := dec.ReadToken()
		if errors.Is(err, io.EOF) {
			return nil
		}

		if err != nil {
			return err
		}

		kind := tok.Kind()
		top := len(stack) - 1
		switch {
		case kind == '{' || kind == '[':
			stack = append(stack, docFrame{object: kind == '{'})
		case kind == '}' || kind == ']':
			stack = stack[:top]
			if top > 0 {
				stack[top-1].named = false
			}
		case top >= 0 && stack[top].object && !stack[top].named:
			stack[top].name, stack[top].named = tok.String(), true
		default:
			if kind == '"' && len(stack) == 4 && stack[0].name == "versions" && stack[2].name == "dist" &&
				stack[3].name == "tarball" && stack[1].object && stack[2].object && stack[3].object {
				tok = jsontext.String(fn(stack[1].name, tok.String()))
			}

			if top >= 0 {
				stack[top].named = false
			}
		}

		if err := enc.WriteToken(tok); err != nil {
			return err
		}
	}
}

// pointTarballs points every tarball of an upstream's document at the registry, under the name npm gives it.
func pointTarballs(doc []byte, name, base string) ([]byte, error) {
	var out bytes.Buffer
	err := eachTarball(bytes.NewReader(doc), &out, func(version, _ string) string {
		return base + name + "/-/" + tarballFile(name, version)
	})

	return out.Bytes(), err
}

// tarballURL is where an upstream's document says a version's tarball is, empty for a version it does not list.
func tarballURL(doc io.Reader, version string) (string, error) {
	found := ""
	err := eachTarball(doc, io.Discard, func(v, url string) string {
		if v == version {
			found = url
		}

		return url
	})

	return found, err
}
