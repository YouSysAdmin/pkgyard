package cli

import (
	"cmp"
	"fmt"
	"net/url"
	"strconv"
	"time"

	"github.com/spf13/cobra"
	"github.com/yousysadmin/pkgyard/internal/cli/usage"
)

// newAuditCmd lists the write trail, administrators only.
func newAuditCmd() *cobra.Command {
	var f remoteFlags
	cmd := usage.Parent("audit", "Browse who changed what")

	f.bind(cmd)
	cmd.AddCommand(newAuditListCmd(&f))

	return cmd
}

func newAuditListCmd(f *remoteFlags) *cobra.Command {
	var (
		userID, action, target, result, project string
		limit                                   int
	)
	list := &cobra.Command{
		Use:   "list",
		Short: "List the newest entries",
		Args:  exactArgs(0),
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := f.client()
			if err != nil {
				return err
			}

			q := url.Values{}
			q.Set("limit", strconv.Itoa(limit))
			if userID != "" {
				id, err := userRef(cmd.Context(), c, userID)
				if err != nil {
					return err
				}

				q.Set("user_id", id)
			}

			if action != "" {
				q.Set("action", action)
			}

			if target != "" {
				q.Set("target", target)
			}

			if result != "" {
				q.Set("outcome", result)
			}

			if project != "" {
				p, err := projectRef(cmd.Context(), c, project)
				if err != nil {
					return err
				}

				q.Set("project", p.ID)
			}

			var out struct {
				Entries []struct {
					At        time.Time      `json:"at"`
					UserEmail string         `json:"user_email"`
					Summary   string         `json:"summary"`
					Outcome   string         `json:"outcome"`
					Error     string         `json:"error"`
					Action    string         `json:"action"`
					Status    int            `json:"status"`
					Detail    map[string]any `json:"detail"`
				} `json:"entries"`
				Total int `json:"total"`
			}
			if err := c.Do(cmd.Context(), "GET", "/api/v1/audit?"+q.Encode(), nil, &out); err != nil {
				return err
			}

			if f.asJSON {
				return printJSON(cmd.OutOrStdout(), out)
			}

			rows := make([][]string, 0, len(out.Entries))
			for _, e := range out.Entries {
				what, result := e.Summary, e.Outcome
				what = cmp.Or(what, e.Action)

				if result == "ok" || result == "" {
					result = "done"
				}

				if e.Error != "" {
					result += ", " + e.Error
				}

				rows = append(rows, []string{e.At.Local().Format(time.RFC3339), cmp.Or(e.UserEmail, "-"), what, result})
			}

			table(cmd.OutOrStdout(), []string{"WHEN", "WHO", "WHAT", "RESULT"}, rows)
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%d of %d entries\n", len(out.Entries), out.Total)

			return nil
		},
	}
	list.Flags().StringVar(&userID, "user", "", "the account's email")
	list.Flags().StringVar(&action, "action", "", "a word of what was done, e.g. web-1 or deleted")
	list.Flags().StringVar(&result, "result", "", "ok, refused, rejected or failed")
	list.Flags().StringVar(&target, "target", "", "object id the action was on")
	list.Flags().StringVar(&project, "project", "", "entries made in this project, by name or id")
	list.Flags().IntVar(&limit, "limit", 50, "entries to show")

	return list
}
