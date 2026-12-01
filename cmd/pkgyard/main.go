// Command pkgyard is the operator CLI. It drives a server over its API (projects, users, repositories, packages) and
// carries no server code, no Fiber, no database and no console, see internal/cli.
package main

import (
	"github.com/yousysadmin/pkgyard/internal/cli"
	"github.com/yousysadmin/pkgyard/internal/cli/usage"
	"github.com/yousysadmin/pkgyard/pkg"
)

func main() {
	root := cli.NewRoot()
	usage.Main(root, pkg.AppName, func(err error) string { return cli.Message(root, err) }, cli.ExitCode)
}
