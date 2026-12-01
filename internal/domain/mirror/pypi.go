package mirror

import (
	"regexp"
	"strings"
	"time"
)

// pypiPolicy mirrors a Python package index, pypi.org/simple or its like, its address the index's root. Two kinds of
// cached path: simple/<name>/ for a project's page, asked for as JSON (PEP 691) or HTML (PEP 503), and
// files/<name>/<file> for a file it lists, with <file>.metadata for its core metadata (PEP 658). A file is fetched
// from the URL the page gives, on whatever host, the pypi package says which.
type pypiPolicy struct{}

// PyPIName is a project name as the index normalizes it (PEP 503): lowercase, runs of - _ . as one -.
var PyPIName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)

// PyPIFile is a distribution's file name as the index lists it.
var PyPIFile = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+!-]*$`)

var pypiSeparators = regexp.MustCompile(`[-_.]+`)

// PyPINormalize is a project name as PEP 503 normalizes it.
func PyPINormalize(name string) string {
	return strings.ToLower(pypiSeparators.ReplaceAllString(name, "-"))
}

// PyPIJSON is the media type of a project's page as JSON, PEP 691.
const PyPIJSON = "application/vnd.pypi.simple.v1+json"

// pypiSplit cuts a cached path into its kind, the project and, for a file, its name.
func pypiSplit(path string) (kind, name, file string, ok bool) {
	kind, rest, found := strings.Cut(path, "/")
	if !found {
		return "", "", "", false
	}

	switch kind {
	case "simple":
		name, found = strings.CutSuffix(rest, "/")

		return kind, name, "", found && PyPIName.MatchString(name)
	case "files":
		name, file, found = strings.Cut(rest, "/")

		return kind, name, file, found && PyPIName.MatchString(name) && PyPIFile.MatchString(file)
	}

	return "", "", "", false
}

// Allowed takes a project's page and the files of a normalized project name.
func (pypiPolicy) Allowed(path string) bool {
	_, _, _, ok := pypiSplit(path)

	return ok
}

// Immutable is a file: once uploaded it never changes.
func (pypiPolicy) Immutable(path string) bool { return strings.HasPrefix(path, "files/") }

// DefaultTTL is five minutes: a release upstream reaches the mirror's clients within it.
func (pypiPolicy) DefaultTTL() time.Duration { return 5 * time.Minute }

// Headers are the body's type and date, a page is rewritten before it is served.
func (pypiPolicy) Headers() []string { return []string{"Content-Type", "ETag", "Last-Modified"} }

// Request asks for a page under the index's root, JSON preferred, HTML taken. A file's URL is the page's.
func (pypiPolicy) Request(path string) (string, map[string]string) {
	kind, name, file, _ := pypiSplit(path)
	if kind == "files" {
		return name + "/" + file, nil
	}

	return name + "/", map[string]string{"Accept": PyPIJSON + ", text/html;q=0.1"}
}
