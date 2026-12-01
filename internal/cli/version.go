package cli

import (
	"github.com/spf13/cobra"

	"github.com/yousysadmin/pkgyard/internal/cli/usage"
	"github.com/yousysadmin/pkgyard/pkg"
)

func newVersionCmd() *cobra.Command { return usage.VersionCmd(pkg.AppName, pkg.Version) }
