package mirror

import (
	"regexp"
	"strings"
	"time"
)

// gemPolicy mirrors a RubyGems source, rubygems.org or its like: the compact index Bundler reads (versions, names,
// info), the full index older clients read (specs and quick gemspecs) and the gems. Nothing else of the upstream
// is reached, so a mirror is no open proxy to its API.
type gemPolicy struct{}

var (
	gemName = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	gemFile = regexp.MustCompile(`^[A-Za-z0-9._+-]+\.gem$`)
	gemSpec = regexp.MustCompile(`^[A-Za-z0-9._+-]+\.gemspec\.rz$`)
)

var gemIndexes = map[string]bool{
	"versions": true, "names": true,
	"specs.4.8.gz": true, "latest_specs.4.8.gz": true, "prerelease_specs.4.8.gz": true,
}

// Allowed takes the compact index, the full index and the gem files.
func (gemPolicy) Allowed(path string) bool {
	if gemIndexes[path] {
		return true
	}

	dir, name, ok := strings.Cut(path, "/")
	switch {
	case !ok:
		return false
	case dir == "info":
		return gemName.MatchString(name)
	case dir == "gems":
		return gemFile.MatchString(name)
	case dir == "quick":
		spec, found := strings.CutPrefix(name, "Marshal.4.8/")

		return found && gemSpec.MatchString(spec)
	}

	return false
}

// Immutable is a gem or its quick gemspec: a version once pushed never changes.
func (gemPolicy) Immutable(path string) bool {
	return strings.HasPrefix(path, "gems/") || strings.HasPrefix(path, "quick/")
}

// DefaultTTL is five minutes: a gem pushed upstream reaches the mirror's clients within it.
func (gemPolicy) DefaultTTL() time.Duration { return 5 * time.Minute }

// Request asks the upstream for the path as it is, its characters are those Allowed takes.
func (gemPolicy) Request(path string) (string, map[string]string) { return path, nil }

// Headers are those Bundler checks an append to its copy of the index with, and the body's type and date.
func (gemPolicy) Headers() []string {
	return []string{"Content-Type", "ETag", "Repr-Digest", "Digest", "Last-Modified"}
}
