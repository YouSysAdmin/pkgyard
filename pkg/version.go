package pkg

// AppName is the server and operator CLI binary name.
const AppName = "pkgyard"

// Version is the build's version string, "devel" in a plain `go build` and the git description in a release.
// A var rather than a const because -ldflags -X can only write a var.
var Version = "devel"
