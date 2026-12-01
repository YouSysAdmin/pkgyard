// Package pkg owns build-time identity (binary names and the version string).
// Version is a var so the build can override it via:
//
//	-ldflags "-X github.com/yousysadmin/pkgyard/pkg.Version=$(git describe --tags --always --dirty)"
package pkg
