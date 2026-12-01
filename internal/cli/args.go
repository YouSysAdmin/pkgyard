package cli

import (
	"github.com/spf13/cobra"

	"github.com/yousysadmin/pkgyard/internal/cli/usage"
)

func exactArgs(n int) cobra.PositionalArgs { return usage.ExactArgs(n) }

func yesNo(b bool) string {
	if b {
		return "yes"
	}

	return "no"
}
