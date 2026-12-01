// Package domain holds what every domain handler shares: the request context the auth
// middleware fills and handlers read.
package domain

// Need is what a request asks of a repository through a package protocol: to read it, to write to it, or to delete
// from it.
type Need int

const (
	NeedRead Need = iota
	NeedWrite
	NeedDelete
)
