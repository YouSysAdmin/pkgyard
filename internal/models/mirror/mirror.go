// Package mirror is a repository format's upstream and what was fetched from it, as they are stored.
package mirror

import (
	"strings"
	"time"
)

// Upstream is where a format of a repository fetches the files it does not hold. MetadataTTL is how long a file that
// changes upstream is served before it is asked for again.
type Upstream struct {
	RepoID      string        `json:"-"`
	Format      string        `json:"format"`
	URL         string        `json:"url"`
	MetadataTTL time.Duration `json:"-"`

	// Private are names never asked of the upstream, an npm scope standing for every name under it, a name ending in
	// * for every name it begins.
	Private []string `json:"private"`

	// Proxy is the proxy of outbound.proxies the upstream is reached through, empty for none.
	Proxy string `json:"proxy"`

	// Username and Password sign in to the upstream, the password sealed, never answered, HasPassword says there is
	// one.
	Username    string `json:"username"`
	Password    string `json:"-"`
	HasPassword bool   `json:"has_password"`

	// Key is the keys an OS mirror's upstream signs with, armored, KeyFingerprints theirs, set where it is answered.
	// Resign signs the upstream's indexes again with the repository's key once Key checked them, machines trusting
	// the mirror's key.
	Key             string    `json:"-"`
	KeyFingerprints []string  `json:"key_fingerprints,omitempty"`
	Resign          bool      `json:"resign"`
	CreatedAt       time.Time `json:"created_at"`
}

// IsPrivate reports whether a name is one the upstream is never asked for.
func (u *Upstream) IsPrivate(name string) bool {
	for _, p := range u.Private {
		if name == p || (strings.HasPrefix(p, "@") && !strings.Contains(p, "/") && strings.HasPrefix(name, p+"/")) ||
			(strings.HasSuffix(p, "*") && strings.HasPrefix(name, strings.TrimSuffix(p, "*"))) {
			return true
		}
	}

	return false
}

// Refresh is what a mirror of an OS repository keeps fresh: its targets in the format's words, how often, and how
// its last run went, how many files it fetched or why it failed.
type Refresh struct {
	RepoID      string     `json:"-"`
	Targets     []string   `json:"targets"`
	EverySecs   int        `json:"every_seconds"`
	NextRunAt   time.Time  `json:"next_run_at"`
	LastRunAt   *time.Time `json:"last_run_at"`
	LastError   string     `json:"last_error"`
	LastFetched int        `json:"last_fetched"`
}

// Entry is one path fetched from an upstream: its status, the body's blob for a 200, the upstream's headers a client
// is answered with, and how long it is served before it is asked for again.
type Entry struct {
	RepoID       string
	Format       string
	Path         string
	Status       int
	BlobHash     string
	Size         int64
	Headers      map[string]string
	Immutable    bool
	FetchedAt    time.Time
	ExpiresAt    time.Time
	LastAccessAt time.Time

	// Pinned is fetched ahead by a sync rule, never evicted.
	Pinned bool
}

// Fresh reports whether the entry may be served without asking the upstream.
func (e *Entry) Fresh(now time.Time) bool { return e.Immutable || now.Before(e.ExpiresAt) }

// Stats is how much a repository's caches hold.
type Stats struct {
	Format  string `json:"format"`
	Entries int    `json:"entries"`
	Bytes   int64  `json:"bytes"`
}
