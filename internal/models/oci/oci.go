// Package oci is what an OCI repository holds, as it is stored: manifests of images, the tags pointing at them, and
// uploads in progress. Digests are sha256 in hex, the blob store's keys, "sha256:" is added on the wire.
package oci

import "time"

// Manifest is one manifest of an image: an image manifest, an index of them, or an artifact's.
type Manifest struct {
	RepoID       string
	Image        string
	Digest       string
	MediaType    string
	ArtifactType string
	Size         int64
	Subject      string
	Blobs        []string
	Children     []string
	Platforms    []string
	PushedBy     string
	CreatedAt    time.Time
}

// Tag points a name at a manifest of an image.
type Tag struct {
	Image     string
	Tag       string
	Digest    string
	PushedBy  string
	UpdatedAt time.Time
}

// SyncRule is what an OCI mirror fetches ahead of any pull: an image of the upstream, a tag or a glob of tags with
// how many of the newest matching it, the platforms of a multi-architecture image (all for every one), how often.
type SyncRule struct {
	ID          string     `json:"id"`
	RepoID      string     `json:"-"`
	Image       string     `json:"image"`
	Tags        string     `json:"tags"`
	Keep        int        `json:"keep"`
	Platforms   []string   `json:"platforms"`
	EverySecs   int        `json:"every_seconds"`
	NextRunAt   time.Time  `json:"next_run_at"`
	LastRunAt   *time.Time `json:"last_run_at"`
	LastError   string     `json:"last_error"`
	LastFetched []string   `json:"last_fetched"`
	CreatedBy   string     `json:"created_by"`
	CreatedAt   time.Time  `json:"created_at"`
}

// Upload is a blob upload in progress, the chunks sent so far in order and their total size.
type Upload struct {
	ID        string
	RepoID    string
	Chunks    []string
	Size      int64
	CreatedAt time.Time
	UpdatedAt time.Time
}
