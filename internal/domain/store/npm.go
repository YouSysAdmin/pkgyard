package store

import "context"

// NPMStore persists the dist-tags of the npm packages a repository holds.
type NPMStore interface {
	// Tags reads a package's dist-tags, tag to version.
	Tags(ctx context.Context, repoID, name string) (map[string]string, error)

	// SetTag points a tag at a version.
	SetTag(ctx context.Context, repoID, name, tag, version string) error

	// DeleteTag removes a tag, false when there was none.
	DeleteTag(ctx context.Context, repoID, name, tag string) (bool, error)

	// DeleteTags removes every tag of a package.
	DeleteTags(ctx context.Context, repoID, name string) error
}
