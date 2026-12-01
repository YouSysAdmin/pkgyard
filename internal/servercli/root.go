package servercli

import (
	"github.com/spf13/cobra"

	"github.com/yousysadmin/pkgyard/internal/cli/usage"
	"github.com/yousysadmin/pkgyard/pkg"
)

// Name is the binary's name, in messages and help.
const Name = "pkgyard-server"

// ExitCode maps a command's error to the process exit status, as pkgyard does.
func ExitCode(err error) int { return usage.ExitCode(err) }

// NewRoot builds the root command. Errors are silenced here and printed once by main.
func NewRoot() *cobra.Command {
	root := usage.Root(Name, "The pkgyard server: API, repositories and console", pkg.Version)
	root.PersistentFlags().String("config", "", "config file path (yaml), defaults to ./pkgyard.yaml")

	root.AddCommand(newServeCmd(), newSetPasswordCmd(), newStorageCmd(), newRepoCmd(), usage.VersionCmd(Name, pkg.Version))

	return root
}
