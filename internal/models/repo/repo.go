// Package repo is a package repository and the packages in it, as they are stored.
package repo

import "time"

// Visibility is who reads a repository: anyone, or the project's members and tokens.
type Visibility string

// The visibilities.
const (
	Public  Visibility = "public"
	Private Visibility = "private"
)

// Type is what a repository serves, set when it is made.
type Type string

// The repository types: system packages of every OS format, an npm registry, a RubyGems source, a Python index, an
// OCI registry of container images and artifacts.
const (
	System Type = "system"
	NPM    Type = "npm"
	Gem    Type = "gem"
	PyPI   Type = "pypi"
	OCI    Type = "oci"
)

// Types are the repository types, in the order the console offers them.
var Types = []Type{System, OCI, NPM, Gem, PyPI}

// SignPackages is when an uploaded package is signed with the repository's key.
type SignPackages string

// The package signing policies.
const (
	SignOff      SignPackages = "off"
	SignUnsigned SignPackages = "unsigned"
	SignAll      SignPackages = "all"
)

// Repo is a repository in a project, holding packages of any format. Formats, PackageCount and Size are its
// statistics, read apart from the row and zero until they are, counting what a mirror keeps of its upstream too: the packages it has cached, every file's size.
type Repo struct {
	ID           string     `json:"id"`
	ProjectID    string     `json:"project_id"`
	Project      string     `json:"project"`
	Name         string     `json:"name"`
	Type         Type       `json:"type"`
	Visibility   Visibility `json:"visibility"`
	Description  string     `json:"description"`
	KeepVersions int        `json:"keep_versions"`

	// ProtectedTags are the tags of an OCI repository its retention never drops, globs.
	ProtectedTags []string `json:"protected_tags"`

	// Architectures are those every dist is indexed for, the format's defaults when empty.
	Architectures []string `json:"architectures"`

	// Browse lists a directory of the repository to a browser.
	Browse       bool   `json:"browse"`
	SigningKeyID string `json:"signing_key_id"`
	SigningKey   string `json:"signing_key"`

	// SigningKeyFingerprint names the key to trust: pacman signs it locally by it, apk keeps its RSA half by it.
	SigningKeyFingerprint string `json:"signing_key_fingerprint"`

	// SignPackages is when an upload is signed, for a format whose files carry a signature.
	SignPackages SignPackages `json:"sign_packages"`
	CreatedBy    string       `json:"created_by,omitempty"`
	CreatedAt    time.Time    `json:"created_at"`
	Formats      []string     `json:"formats"`
	PackageCount int          `json:"package_count"`
	Size         int64        `json:"size"`
}

// Package is one file in a repository, of one format, where its dist and component put it. Path is where it is served
// under the format's directory, BlobHash
// the sha256 of the file and the blob store's key. Fields is the format's own, see pkgformat.Meta.
type Package struct {
	ID        string `json:"id"`
	RepoID    string `json:"repo_id"`
	Format    string `json:"format"`
	Dist      string `json:"dist"`
	Component string `json:"component"`
	Name      string `json:"name"`
	Version   string `json:"version"`
	Arch      string `json:"arch"`
	Path      string `json:"path"`
	BlobHash  string `json:"sha256"`
	// ContentHash tells the package from another however it is signed, see pkgformat.PackageSigner, BlobHash for a
	// format that is not signed into the file.
	ContentHash string         `json:"content_sha256,omitempty"`
	Size        int64          `json:"size"`
	MD5         string         `json:"md5"`
	SHA1        string         `json:"sha1"`
	SHA512      string         `json:"sha512"`
	Summary     string         `json:"summary"`
	Fields      map[string]any `json:"fields,omitempty"`
	UploadedBy  string         `json:"uploaded_by,omitempty"`
	CreatedAt   time.Time      `json:"created_at"`
}

// Public reports whether anyone may read the repository.
func (r *Repo) Public() bool { return r.Visibility == Public }
