package system

import (
	"github.com/yousysadmin/pkgyard/internal/core/env"
	"github.com/yousysadmin/pkgyard/internal/database"
)

// Response describes the installation.
type Response struct {
	Version     string `json:"version"`
	ConsolePath string `json:"console_path"`
	PublicURL   string `json:"public_url"`

	// Storage is the blob backend, fs or s3.
	Storage string `json:"storage"`

	// Replicas are the read replicas and their state, empty with none and for anyone but an administrator.
	Replicas []database.ReplicaStatus `json:"replicas"`
}

// ProxiesResponse are the names of outbound.proxies, what a repository or a webhook may pick, direct besides.
type ProxiesResponse struct {
	Proxies []string `json:"proxies"`
}

// ConfigResponse is every setting, the secrets left out.
type ConfigResponse struct {
	Settings []env.Setting `json:"settings"`
}

// CollectResponse is what a collection deleted: the stored files nothing named any more, and their bytes.
type CollectResponse struct {
	Deleted int   `json:"deleted"`
	Freed   int64 `json:"freed"`
	// GraceSeconds is how old a file had to be to go, younger ones wait for a later collection.
	GraceSeconds int `json:"grace_seconds"`
}
