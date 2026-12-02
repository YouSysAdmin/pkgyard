package audit

import auditmodel "github.com/yousysadmin/pkgyard/internal/models/audit"

// ListResponse is a page of entries.
type ListResponse struct {
	Entries []*auditmodel.Entry `json:"entries"`
	Total   int                 `json:"total"`
}
