package repo

import (
	"github.com/yousysadmin/pkgyard/internal/domain/store"
	mirrormodel "github.com/yousysadmin/pkgyard/internal/models/mirror"
	repomodel "github.com/yousysadmin/pkgyard/internal/models/repo"
)

// Requests.

type createInput struct {
	Name         string `json:"name"          validate:"required,slug"`
	Type         string `json:"type"          validate:"omitempty,oneof=system oci npm gem pypi"`
	Visibility   string `json:"visibility"    validate:"omitempty,oneof=public private"`
	Description  string `json:"description"   validate:"max=500"`
	KeepVersions int    `json:"keep_versions" validate:"min=0,max=1000"`

	// ProtectedTags are the tags an OCI repository's retention never drops, globs, latest when not given.
	ProtectedTags []string `json:"protected_tags" validate:"max=64"`
	Architectures []string `json:"architectures" validate:"max=32"`
	Browse        bool     `json:"browse"`

	// Upstream is where an npm, gem or pypi repository fetches what it does not hold, the URL.
	Upstream string `json:"upstream" validate:"max=2048"`

	// UpstreamPrivate are the names an npm or pypi repository never asks of its upstream, a scope or a name ending
	// in * for every name under it.
	UpstreamPrivate []string `json:"upstream_private" validate:"max=64"`

	// Proxy is the proxy of outbound.proxies the upstream is reached through, by name, direct or empty for none.
	Proxy string `json:"proxy" validate:"max=32"`

	// UpstreamFormat is the format a system repository mirrors of its upstream, apt, rpm, arch or apk.
	UpstreamFormat string `json:"upstream_format" validate:"omitempty,oneof=apt rpm arch apk"`

	// UpstreamUsername and UpstreamPassword sign an OCI repository in to the registry it mirrors.
	UpstreamUsername string `json:"upstream_username" validate:"max=256"`
	UpstreamPassword string `json:"upstream_password" validate:"max=4096"`

	// UpstreamKey is the keys an OS mirror's upstream signs with, armored or binary, or UpstreamKeyURL where the
	// upstream publishes them. Resign signs the upstream's apt indexes again with the repository's key once they
	// checked them.
	UpstreamKey    string `json:"upstream_key"     validate:"max=1048576"`
	UpstreamKeyURL string `json:"upstream_key_url" validate:"max=2048"`
	Resign         bool   `json:"resign"`

	SigningKey   string `json:"signing_key"   validate:"max=64"`
	SignPackages string `json:"sign_packages" validate:"omitempty,oneof=off unsigned all"`
}

type updateInput struct {
	Name         *string `json:"name"          validate:"omitempty,slug"`
	Visibility   *string `json:"visibility"    validate:"omitempty,oneof=public private"`
	Description  *string `json:"description"   validate:"omitempty,max=500"`
	KeepVersions *int    `json:"keep_versions" validate:"omitempty,min=0,max=1000"`

	// ProtectedTags sets the tags an OCI repository's retention never drops.
	ProtectedTags *[]string `json:"protected_tags" validate:"omitempty,max=64"`
	Architectures *[]string `json:"architectures" validate:"omitempty,max=32"`
	Browse        *bool     `json:"browse"`

	// Upstream sets an npm, gem or pypi repository's upstream, "" removes it with its cache.
	Upstream *string `json:"upstream" validate:"omitempty,max=2048"`

	// UpstreamPrivate sets the names an npm or pypi repository never asks of its upstream.
	UpstreamPrivate *[]string `json:"upstream_private" validate:"omitempty,max=64"`

	// Proxy sets the proxy the upstream is reached through, direct for none.
	Proxy *string `json:"proxy" validate:"omitempty,max=32"`

	// UpstreamUsername and UpstreamPassword set what an OCI repository signs in to its upstream with, "" for none.
	UpstreamUsername *string `json:"upstream_username" validate:"omitempty,max=256"`
	UpstreamPassword *string `json:"upstream_password" validate:"omitempty,max=4096"`

	// UpstreamKey sets the keys an OS mirror's upstream signs with, "" for none, UpstreamKeyURL fetches them from
	// where the upstream publishes them. Resign turns signing the indexes again on or off.
	UpstreamKey    *string `json:"upstream_key"     validate:"omitempty,max=1048576"`
	UpstreamKeyURL *string `json:"upstream_key_url" validate:"omitempty,max=2048"`
	Resign         *bool   `json:"resign"`

	SigningKey   *string `json:"signing_key"   validate:"omitempty,max=64"`
	SignPackages *string `json:"sign_packages" validate:"omitempty,oneof=off unsigned all"`
}

// Responses.

// ListResponse is the request's project's repositories and the formats a new one may be of.
type ListResponse struct {
	Repos   []*repomodel.Repo `json:"repos"`
	Formats []string          `json:"formats"`
}

// ClearCacheResponse is how many cached files a mirror dropped.
type ClearCacheResponse struct {
	Dropped int `json:"dropped"`
}

// GetResponse is one repository, the address clients reach it at, the architectures its dists are indexed for, the
// places it holds packages in, and the dists whose index is waiting to be built, with why the last try failed.
type GetResponse struct {
	Repo   *repomodel.Repo `json:"repo"`
	URL    string          `json:"url"`
	Arches []string        `json:"arches"`

	// Upstream is where an npm, gem or pypi repository fetches what it does not hold, Cache what it has cached.
	Upstream *mirrormodel.Upstream `json:"upstream,omitempty"`
	Cache    *mirrormodel.Stats    `json:"cache,omitempty"`

	Dists   []store.Dist           `json:"dists"`
	Pending []store.PublishRequest `json:"pending"`
}
