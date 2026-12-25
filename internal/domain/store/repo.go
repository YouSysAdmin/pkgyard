package store

import (
	"context"
	"time"

	tokenmodel "github.com/yousysadmin/pkgyard/internal/models/accesstoken"
	repomodel "github.com/yousysadmin/pkgyard/internal/models/repo"
	keymodel "github.com/yousysadmin/pkgyard/internal/models/signingkey"
)

// RepoChange is what an update changes of a repository, nil for what stays as it is.
type RepoChange struct {
	Name, Visibility, Description *string
	KeepVersions                  *int
	ProtectedTags, Architectures  *[]string
	Browse                        *bool
	SigningKeyID, SignPackages    *string
}

// RepoStore persists repositories. A list and a read carry the package count and size.
type RepoStore interface {
	// List returns the repositories of a project by name with their statistics, every project's for an empty one.
	List(ctx context.Context, projectID string) ([]*repomodel.Repo, error)

	// Stats reads a repository's statistics into it: Formats, PackageCount and Size, which Get, Find and ByPath leave
	// out, as they cost more the more it holds.
	Stats(ctx context.Context, r *repomodel.Repo) error

	// CountByType is how many repositories there are of each type.
	CountByType(ctx context.Context) (map[string]float64, error)
	Get(ctx context.Context, id string) (*repomodel.Repo, error)

	// Find looks a repository up by id or name in a project, (nil, nil) for none.
	Find(ctx context.Context, projectID, ref string) (*repomodel.Repo, error)

	// ByPath is the repository a served URL names, by the project's name and its own.
	ByPath(ctx context.Context, project, name string) (*repomodel.Repo, error)

	// Create stores a new repository made by the account userID, a name the project already has is a unique
	// violation.
	Create(ctx context.Context, r *repomodel.Repo, userID string) error

	// Update writes what ch changes and nothing else, so a change made meanwhile is not undone.
	Update(ctx context.Context, id string, ch RepoChange) error

	// Delete removes a repository with its packages.
	Delete(ctx context.Context, id string) error
}

// PackageFilter narrows a repository's packages. Name is a substring of the name, the others are matched whole.
type PackageFilter struct {
	RepoID    string
	Format    string
	Dist      string
	Component string
	Arch      string
	Name      string
}

// PackageStore persists the packages of the repositories.
type PackageStore interface {
	List(ctx context.Context, f PackageFilter, limit, offset int) ([]*repomodel.Package, int, error)

	// Get reads a package with its fields.
	Get(ctx context.Context, id string) (*repomodel.Package, error)

	// AtPath is a package of the repository's format served at path with its fields, any of them when several dists
	// hold the file.
	AtPath(ctx context.Context, repoID, format, path string) (*repomodel.Package, error)

	// Create stores a new package uploaded by the account userID, one already in its dist and component is a
	// unique violation.
	Create(ctx context.Context, p *repomodel.Package, userID string) error
	SetContentHash(ctx context.Context, id, hash string) error
	Delete(ctx context.Context, id string) error

	// InDist reads every package of a format's dist with its fields, what its index is built from.
	InDist(ctx context.Context, repoID, format, dist string) ([]*repomodel.Package, error)

	// Dists lists the format, dist, component and architecture the repository holds packages in.
	Dists(ctx context.Context, repoID string) ([]Dist, error)

	// Files lists the paths the repository serves its packages at, once each, by format and path.
	Files(ctx context.Context, repoID string) ([]PackageFile, error)

	// Snapshots lists a repository's snapshots by format and dist, with how many packages each holds.
	Snapshots(ctx context.Context, repoID string) ([]Snapshot, error)

	// Snapshot reads the snapshot a format's dist is, (nil, nil) for a dist that is not one.
	Snapshot(ctx context.Context, repoID, format, dist string) (*Snapshot, error)

	// CreateSnapshot marks a dist as a snapshot of another.
	CreateSnapshot(ctx context.Context, repoID string, s *Snapshot) error

	// DeleteSnapshot removes a snapshot with its packages, in one transaction.
	DeleteSnapshot(ctx context.Context, repoID, format, dist string) error

	// InFormat reads every package of a format of the repository with its fields, oldest first.
	InFormat(ctx context.Context, repoID, format string) ([]*repomodel.Package, error)

	// Named reads every version of a package of a format with its fields, oldest first.
	Named(ctx context.Context, repoID, format, name string) ([]*repomodel.Package, error)

	// Names is the distinct names of a format's packages in the repository, sorted, limited to among when it is not nil.
	Names(ctx context.Context, repoID, format string, among []string) ([]string, error)

	// FormatStats counts every repository's packages and their bytes by format.
	FormatStats(ctx context.Context) (count, size map[string]float64, err error)
}

// PackageFile is a path a package is served at, under its format's directory, its size, when it was uploaded, and whether a detached signature is
// served beside it.
type PackageFile struct {
	Format      string
	Path        string
	Size        int64
	CreatedAt   time.Time
	DetachedSig bool
}

// Dist is one place of a repository and how many packages it holds.
type Dist struct {
	Format    string `json:"format"`
	Dist      string `json:"dist"`
	Component string `json:"component"`
	Arch      string `json:"arch"`
	Packages  int    `json:"packages"`
}

// SigningKeyStore persists the projects' signing keys. The secret is stored sealed and read on its own.
type SigningKeyStore interface {
	List(ctx context.Context, projectID string) ([]*keymodel.Key, error)
	Get(ctx context.Context, id string) (*keymodel.Key, error)

	// Find looks a key up by id or name in a project, (nil, nil) for none.
	Find(ctx context.Context, projectID, ref string) (*keymodel.Key, error)

	// Create stores a key with its sealed secret, made or imported by userID. A name the project has is a unique
	// violation.
	Create(ctx context.Context, k *keymodel.Key, sealed, userID string) error

	// Sealed is the key's sealed secret, empty for no key.
	Sealed(ctx context.Context, id string) (string, error)

	// Delete removes a key, one a repository signs with is refused by the reference.
	Delete(ctx context.Context, id string) error
}

// PublishRequest is a dist whose index is to be built, as claimed by one publisher. RequestedAt is the moment
// it was asked for, which a later request moves.
type PublishRequest struct {
	RepoID      string    `json:"repo_id"`
	Format      string    `json:"format"`
	Dist        string    `json:"dist"`
	RequestedAt time.Time `json:"requested_at"`
	Attempts    int       `json:"attempts"`
	LastError   string    `json:"last_error"`
}

// BlobRef is one row that names a blob: a package, an index file, a mirror's cached file, an image's blob, manifest
// or upload chunk. Path is where it is served, the images that name it for an image blob.
type BlobRef struct {
	Hash    string
	Kind    string
	Project string
	Repo    string
	Format  string
	Path    string
	Size    int64
}

// BlobFilter narrows the blob references. Hash is a prefix of the hash, the others are matched whole.
type BlobFilter struct {
	Hash    string
	Project string
	Repo    string
	Format  string
}

// BlobUsage is what a repository's rows name: the distinct blobs and their bytes. A blob two repositories name
// counts in both.
type BlobUsage struct {
	Project string
	Repo    string
	Blobs   int
	Bytes   int64
}

// NamedBlob is a hash some row names, with the smallest and largest size the rows say, -1 when none says one.
type NamedBlob struct {
	Hash    string
	MinSize int64
	MaxSize int64
}

// IndexFile is one published file of a dist's index.
type IndexFile struct {
	Format      string    `json:"format"`
	Dist        string    `json:"dist"`
	Path        string    `json:"path"`
	BlobHash    string    `json:"sha256"`
	Size        int64     `json:"size"`
	PublishedAt time.Time `json:"published_at"`
}

// PublishStore holds what is to be published and what is.
type PublishStore interface {
	// Request asks for the index of the format's dist to be built again.
	Request(ctx context.Context, repoID, format, dist string, at time.Time) error

	// RequestAll asks for every dist of the repository, those with packages and those with an index.
	RequestAll(ctx context.Context, repoID string, at time.Time) error

	// Claim takes up to limit requests that have been still since before cutoff and that no publisher holds, for
	// lease. Another publisher does not see them until the lease ends.
	Claim(ctx context.Context, cutoff time.Time, lease time.Duration, limit int) ([]PublishRequest, error)

	// Done drops a request built as it was claimed, or frees it for the next round when it was asked for again
	// meanwhile.
	Done(ctx context.Context, r PublishRequest) error

	// Failed records why a request was not built and holds it until retry.
	Failed(ctx context.Context, r PublishRequest, reason string, retry time.Time) error

	// Pending lists the repository's requests not built yet.
	Pending(ctx context.Context, repoID string) ([]PublishRequest, error)

	// Replace makes files the dist's whole index, in one transaction. A file of the old index the new one lacks is
	// kept as superseded, still served, until DropSuperseded. No files removes the index at once.
	Replace(ctx context.Context, repoID, format, dist string, files []IndexFile) error

	// DropSuperseded removes the index files superseded before cutoff.
	DropSuperseded(ctx context.Context, cutoff time.Time) (int, error)

	// Backlog counts the requests waiting to be built and, of them, the ones whose last try failed.
	Backlog(ctx context.Context) (waiting, failing int, err error)

	// Referenced is which of hashes a package, an index file or a mirror's cache still names.
	Referenced(ctx context.Context, hashes []string) (map[string]bool, error)

	// BlobRefs lists the rows that name blobs, by project, repository, format, kind and path, up to limit.
	BlobRefs(ctx context.Context, f BlobFilter, limit int) ([]BlobRef, error)

	// BlobUsage sums the blobs per repository, and once over all of them with every blob counted once.
	BlobUsage(ctx context.Context, f BlobFilter) ([]BlobUsage, BlobUsage, error)

	// EachNamed calls fn for every hash a row names, in the byte order the blob store lists them.
	EachNamed(ctx context.Context, fn func(NamedBlob) error) error

	// File is the published index file of the repository's format at path, (nil, nil) for none.
	File(ctx context.Context, repoID, format, path string) (*IndexFile, error)

	// Files lists the repository's current index files, the superseded ones left out.
	Files(ctx context.Context, repoID string) ([]IndexFile, error)
}

// AccessTokenStore persists the projects' access tokens. Authenticate finds the live token of a hash.
type AccessTokenStore interface {
	// List returns a project's tokens by name, every project's for an empty project.
	List(ctx context.Context, projectID string) ([]*tokenmodel.Token, error)

	// Create stores a token with the hash of its secret, made by userID. A name the project has is a unique
	// violation.
	Create(ctx context.Context, t *tokenmodel.Token, hash, userID string) error

	// Delete removes a token of the project by id or name, false when it has none.
	Delete(ctx context.Context, projectID, ref string) (bool, error)

	// Authenticate is the unexpired token of a hash, nil for none.
	Authenticate(ctx context.Context, hash string, now time.Time) (*tokenmodel.Credential, error)

	// Touch records a use.
	Touch(ctx context.Context, id string, at time.Time) error
}

// Snapshot is a dist frozen as a copy of another dist of the same format.
type Snapshot struct {
	Format    string    `json:"format"`
	Dist      string    `json:"dist"`
	Source    string    `json:"source"`
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
	Packages  int       `json:"packages"`
}
