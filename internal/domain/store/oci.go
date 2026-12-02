package store

import (
	"context"
	"time"

	ocimodel "github.com/yousysadmin/pkgyard/internal/models/oci"
)

// Retention is an OCI repository's retention: the tags kept per image and those never dropped.
type Retention struct {
	RepoID    string
	Keep      int
	Protected []string
}

// OCIStore persists what an OCI repository holds: the blobs linked to it, its manifests and tags, uploads.
type OCIStore interface {
	// LinkBlob links a blob to a repository, nothing when it is linked already.
	LinkBlob(ctx context.Context, repoID, digest string, size int64) error

	// BlobSize is a linked blob's size, false when the repository has no such blob.
	BlobSize(ctx context.Context, repoID, digest string) (int64, bool, error)

	// UnlinkBlob removes a blob from a repository, false when it had none.
	UnlinkBlob(ctx context.Context, repoID, digest string) (bool, error)

	// Unlinked are those of digests the repository has no blob of.
	Unlinked(ctx context.Context, repoID string, digests []string) ([]string, error)

	// CreateUpload starts an upload.
	CreateUpload(ctx context.Context, u *ocimodel.Upload) error

	// Upload reads an upload of a repository, nil when there is none.
	Upload(ctx context.Context, repoID, id string) (*ocimodel.Upload, error)

	// AppendChunk adds a chunk to an upload that is at offset bytes, false when it is not, another chunk came first.
	AppendChunk(ctx context.Context, id, chunk string, size, offset int64) (bool, error)

	// DeleteUpload drops an upload.
	DeleteUpload(ctx context.Context, id string) error

	// PutManifest stores a manifest, kept as it is when it was there, and points tag at it unless tag is empty.
	PutManifest(ctx context.Context, m *ocimodel.Manifest, tag string) error

	// Manifest reads a manifest of an image by its digest, nil when there is none.
	Manifest(ctx context.Context, repoID, image, digest string) (*ocimodel.Manifest, error)

	// Tagged reads the manifest a tag of an image points at, nil when there is none.
	Tagged(ctx context.Context, repoID, image, tag string) (*ocimodel.Manifest, error)

	// Missing are those of digests the image has no manifest of.
	Missing(ctx context.Context, repoID, image string, digests []string) ([]string, error)

	// Tags lists an image's tags, sorted, after last, at most n, all for n 0.
	Tags(ctx context.Context, repoID, image, last string, n int) ([]string, error)

	// TagList reads an image's tags with what they point at, every image's for image nil.
	TagList(ctx context.Context, repoID string, image *string) ([]*ocimodel.Tag, error)

	// Manifests reads every manifest of a repository.
	Manifests(ctx context.Context, repoID string) ([]*ocimodel.Manifest, error)

	// BlobSizes are the sizes of the blobs linked to a repository, by digest.
	BlobSizes(ctx context.Context, repoID string) (map[string]int64, error)

	// Referrers reads the manifests of an image whose subject is digest.
	Referrers(ctx context.Context, repoID, image, digest string) ([]*ocimodel.Manifest, error)

	// DeleteManifest removes a manifest and the tags on it, false when there was none.
	DeleteManifest(ctx context.Context, repoID, image, digest string) (bool, error)

	// DeleteImage removes every manifest of an image and its tags, answering how many manifests went.
	DeleteImage(ctx context.Context, repoID, image string) (int, error)

	// DeleteTag removes a tag, false when there was none.
	DeleteTag(ctx context.Context, repoID, image, tag string) (bool, error)

	// PruneTag removes a tag for retention while it is still as t read it, false otherwise.
	PruneTag(ctx context.Context, repoID string, t *ocimodel.Tag) (bool, error)

	// PruneManifest removes a manifest for retention when made before then and nothing names it now, false otherwise.
	PruneManifest(ctx context.Context, repoID, image, digest string, before time.Time) (bool, error)

	// SyncRules lists a repository's sync rules, every repository's for "".
	SyncRules(ctx context.Context, repoID string) ([]*ocimodel.SyncRule, error)

	// CreateSyncRule adds a sync rule.
	CreateSyncRule(ctx context.Context, r *ocimodel.SyncRule) error

	// UpdateSyncRule writes what may change of a rule: its image, tags, keep, platforms, interval and next run.
	UpdateSyncRule(ctx context.Context, r *ocimodel.SyncRule) error

	// DeleteSyncRule removes a sync rule of a repository, answering it, nil when there was none.
	DeleteSyncRule(ctx context.Context, repoID, id string) (*ocimodel.SyncRule, error)

	// RunSyncRuleNow makes a rule of a repository due now, false when there is none.
	RunSyncRuleNow(ctx context.Context, repoID, id string) (bool, error)

	// ClaimSyncRules claims at most limit due rules until lease runs out.
	ClaimSyncRules(ctx context.Context, lease time.Duration, limit int) ([]*ocimodel.SyncRule, error)

	// FinishSyncRule records a run of a rule, releases it and makes it due again after its interval.
	FinishSyncRule(ctx context.Context, id string, at time.Time, runErr string, fetched []string) error

	// Retained are the OCI repositories holding pushed images whose retention is on, keep_versions above 0.
	Retained(ctx context.Context) ([]Retention, error)

	// DropUploads drops the uploads untouched since before.
	DropUploads(ctx context.Context, before time.Time) (int, error)

	// UnlinkUnused unlinks the blobs linked before that no manifest of their repository names.
	UnlinkUnused(ctx context.Context, before time.Time) (int, error)
}
