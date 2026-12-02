package servercli

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/yousysadmin/pkgyard/internal/cli/usage"
	repomodel "github.com/yousysadmin/pkgyard/internal/models/repo"
)

func newRepoCmd() *cobra.Command {
	cmd := usage.Parent("repo", "Act on the repositories from the server's side")
	cmd.AddCommand(newRepoRebuildCmd())

	return cmd
}

// repo rebuild asks for indexes to be built again, what an upgrade that changes how they are written wants. A
// running server's publisher builds them, the command only files the requests.
func newRepoRebuildCmd() *cobra.Command {
	var all bool
	cmd := &cobra.Command{
		Use:   "rebuild [<project>/<repo>...]",
		Short: "Have every index of the repositories named, or of all with --all, built again",
		Long: `File a publish request for every dist of the repositories named, or of every
repository with --all. A running server builds them within seconds, this
command does not need one to run alongside it.`,
		Example: "  pkgyard-server repo rebuild --all\n  pkgyard-server repo rebuild acme/stable acme/tools",
		RunE: func(cmd *cobra.Command, args []string) error {
			if all == (len(args) > 0) {
				return usage.Errorf("name repositories as project/repo, or pass --all")
			}

			rt, err := openStore(cmd, false)
			if err != nil {
				return err
			}

			defer func() { _ = rt.DB.Close() }()

			ctx := cmd.Context()
			repos, err := rt.Store.Repo.List(ctx, "")
			if err != nil {
				return err
			}

			wanted := map[string]bool{}
			for _, a := range args {
				if !strings.Contains(a, "/") {
					return usage.Errorf("%s is not project/repo", a)
				}

				wanted[a] = true
			}

			// Every name is found before any rebuild is asked for, a typo asks for none.
			var picked []*repomodel.Repo
			for _, r := range repos {
				name := r.Project + "/" + r.Name
				if !all && !wanted[name] {
					continue
				}

				delete(wanted, name)
				picked = append(picked, r)
			}

			if len(wanted) > 0 {
				missing := slices.Sorted(maps.Keys(wanted))

				return usage.Errorf("no repository %s", strings.Join(missing, ", "))
			}

			now := time.Now().UTC()
			for _, r := range picked {
				name := r.Project + "/" + r.Name
				if err := rt.Store.Publish.RequestAll(ctx, r.ID, now); err != nil {
					return fmt.Errorf("%s: %w", name, err)
				}

				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s\n", name)
			}

			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%d repositories asked for, a running server builds them\n",
				len(picked))

			return nil
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "every repository")

	return cmd
}
