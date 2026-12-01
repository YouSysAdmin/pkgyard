package pkg

import repomodel "github.com/yousysadmin/pkgyard/internal/models/repo"

// Responses.

// ListResponse is a page of a repository's packages.
type ListResponse struct {
	Packages []*repomodel.Package `json:"packages"`
	Total    int                  `json:"total"`
}

// GetResponse is one package with its fields.
type GetResponse struct {
	Package *repomodel.Package `json:"package"`
}
