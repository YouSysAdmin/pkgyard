package cli

import (
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/yousysadmin/pkgyard/internal/cli/usage"
)

// refreshRow is what a mirror keeps fresh, as the API answers it.
type refreshRow struct {
	Refresh *struct {
		Targets     []string   `json:"targets"`
		EverySecs   int        `json:"every_seconds"`
		NextRunAt   time.Time  `json:"next_run_at"`
		LastRunAt   *time.Time `json:"last_run_at"`
		LastError   string     `json:"last_error"`
		LastFetched int        `json:"last_fetched"`
	} `json:"refresh"`
	Format string `json:"format"`
}

func newRepoRefreshCmd(f *remoteFlags) *cobra.Command {
	var targets []string
	var every time.Duration
	var run, off bool
	cmd := &cobra.Command{
		Use:   "refresh <repo>",
		Short: "Keep a mirror of an OS repository's indexes fresh ahead of any machine",
		Long: `A mirror of an OS repository fetches an index when a machine asks for it. With
targets it fetches them every --every as well, the signed index and what a client
reads of it, kept whatever the cache's eviction says, so machines without a way out
read an index of today. A target is in the format's words: dist/component/arch for
apt, the directory above repodata for rpm, repo/arch for pacman, branch/repo/arch
for apk. Without flags, what the mirror keeps fresh and how its last run went.`,
		Example: `  pkgyard repo refresh debian --target bookworm/main/amd64,bookworm-updates/main/amd64
  pkgyard repo refresh rocky --target 9/BaseOS/x86_64/os,9/AppStream/x86_64/os --every 12h
  pkgyard repo refresh vendor --target trixie/main/amd64 --every 5m
  pkgyard repo refresh alpine --target v3.20/main/x86_64 --run
  pkgyard repo refresh debian --off`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := f.client()
			if err != nil {
				return err
			}

			path := repoPath(args[0]) + "/refresh"
			switch {
			case off:
				if err := c.Do(cmd.Context(), "DELETE", path, nil, nil); err != nil {
					return err
				}

				printLine(cmd.ErrOrStderr(), "%s is no longer kept fresh\n", args[0])

				return nil
			case len(targets) > 0:
				if every < time.Minute || every > 720*time.Hour {
					return usage.Errorf("--every is a minute at least, 720h at most")
				}

				body := map[string]any{"targets": usage.SplitList(targets), "every_minutes": int(every.Minutes())}
				if err := c.Do(cmd.Context(), "PUT", path, body, nil); err != nil {
					return err
				}
			case run:
				if err := c.Do(cmd.Context(), "POST", path+"/run", nil, nil); err != nil {
					return err
				}
			}

			var out refreshRow
			if err := c.Do(cmd.Context(), "GET", path, nil, &out); err != nil {
				return err
			}

			if f.asJSON {
				return printJSON(cmd.OutOrStdout(), out)
			}

			w := cmd.OutOrStdout()
			r := out.Refresh
			if r == nil {
				printLine(w, "nothing kept fresh, indexes fetched as machines ask for them\n")

				return nil
			}

			printLine(w, "keeps fresh %s every %s\n", strings.Join(r.Targets, ", "),
				time.Duration(r.EverySecs)*time.Second)
			switch {
			case r.LastRunAt == nil:
				printLine(w, "not run yet\n")
			case r.LastError != "":
				printLine(w, "last run %s, %d files, failed: %s\n", r.LastRunAt.Local().Format("2006-01-02 15:04"),
					r.LastFetched, r.LastError)
			default:
				printLine(w, "last run %s, %d files\n", r.LastRunAt.Local().Format("2006-01-02 15:04"), r.LastFetched)
			}

			return nil
		},
	}
	cmd.Flags().StringSliceVar(&targets, "target", nil, "a target to keep fresh, repeated or comma separated, "+
		"replacing those set")
	cmd.Flags().DurationVar(&every, "every", 6*time.Hour, "how often, 30m, 6h, a minute at least")
	cmd.Flags().BoolVar(&run, "run", false, "refresh now")
	cmd.Flags().BoolVar(&off, "off", false, "stop keeping it fresh")

	return cmd
}
