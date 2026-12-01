// Command pkgyard-server serves the API, the repositories and the console. It also holds the recovery commands that
// need the database, such as set-password, see internal/servercli.
package main

import (
	"github.com/yousysadmin/pkgyard/internal/cli/usage"
	"github.com/yousysadmin/pkgyard/internal/servercli"
)

func main() { usage.Main(servercli.NewRoot(), servercli.Name, nil, nil) }
