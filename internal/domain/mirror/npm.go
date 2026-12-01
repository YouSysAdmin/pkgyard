package mirror

import (
	"regexp"
	"strings"
	"time"
)

// npmPolicy mirrors an npm registry, registry.npmjs.org or its like, by three kinds of cached path: packument/<name>
// for a package's whole document, corgi/<name> for the abbreviated one npm install asks for, much smaller, and
// tarball/<name>/-/<file>.tgz for a version's tarball. The npm package rewrites the tarball URLs of a document it
// serves, the mirror keeps the upstream's bytes.
type npmPolicy struct{}

// NPMName is a package name npm publishes: lowercase, URL safe, under a scope or not.
var NPMName = regexp.MustCompile(`^(@[a-z0-9-~][a-z0-9-._~]*/)?[a-z0-9-~][a-z0-9-._~]*$`)

var npmTarball = regexp.MustCompile(`^[A-Za-z0-9._~-]+\.tgz$`)

// NPMAbbreviated is the media type of the abbreviated document.
const NPMAbbreviated = "application/vnd.npm.install-v1+json"

// npmSplit cuts a cached path into its kind, the package name and, for a tarball, its file name.
func npmSplit(path string) (kind, name, file string, ok bool) {
	kind, rest, found := strings.Cut(path, "/")
	if !found {
		return "", "", "", false
	}

	switch kind {
	case "packument", "corgi":
		return kind, rest, "", NPMName.MatchString(rest)
	case "tarball":
		name, file, found := strings.Cut(rest, "/-/")

		return kind, name, file, found && NPMName.MatchString(name) && npmTarball.MatchString(file)
	}

	return "", "", "", false
}

// Allowed takes the documents and tarballs of a package name npm takes.
func (npmPolicy) Allowed(path string) bool {
	_, _, _, ok := npmSplit(path)

	return ok
}

// Immutable is a tarball: a version once published never changes.
func (npmPolicy) Immutable(path string) bool { return strings.HasPrefix(path, "tarball/") }

// DefaultTTL is five minutes: a version published upstream reaches the mirror's clients within it.
func (npmPolicy) DefaultTTL() time.Duration { return 5 * time.Minute }

// Headers are the body's type and date, the ETag a document is answered with is the mirror's own, its bytes are.
func (npmPolicy) Headers() []string { return []string{"Content-Type", "ETag", "Last-Modified"} }

// Request asks for a document by the name escaped as the registry takes it, @scope%2fname, the abbreviated one with
// its media type, and for a tarball by its path.
func (npmPolicy) Request(path string) (string, map[string]string) {
	kind, name, file, _ := npmSplit(path)
	escaped := strings.Replace(name, "/", "%2f", 1)
	switch kind {
	case "corgi":
		return escaped, map[string]string{"Accept": NPMAbbreviated}
	case "tarball":
		return name + "/-/" + file, nil
	}

	return escaped, map[string]string{"Accept": "application/json"}
}
