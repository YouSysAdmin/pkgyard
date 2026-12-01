package cli

import (
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/yousysadmin/pkgyard/internal/apiclient"
	"github.com/yousysadmin/pkgyard/internal/jsonnum"
)

// remoteFlags are on every command that talks to a server.
type remoteFlags struct {
	server  string
	project string
	asJSON  bool
}

func (f *remoteFlags) bind(cmd *cobra.Command) {
	cmd.PersistentFlags().StringVar(&f.server, "server", "", "server URL, defaults to PKGYARD_SERVER or the saved login")
	cmd.PersistentFlags().StringVar(&f.project, "project", "", "project to act in, defaults to PKGYARD_PROJECT or pkgyard project use")
	cmd.PersistentFlags().BoolVar(&f.asJSON, "json", false, "print the server's answer as JSON")
}

func (f *remoteFlags) client() (*apiclient.Client, error) {
	c, err := apiclient.FromEnvOrSaved(f.server)
	if err != nil {
		return nil, err
	}

	if f.project != "" {
		c.Project = f.project
	}

	return c, nil
}

// printJSON writes v indented.
func printJSON(w io.Writer, v any) error {
	data, err := jsonnum.MarshalIndent(v)
	if err != nil {
		return err
	}

	_, err = w.Write(append(data, '\n'))

	return err
}

// table renders rows with aligned columns. A cell is text a server answered, much of it what another operator wrote,
// facts, packages) or another operator wrote, so each is printed as visibleLine gives it: a control character in one
// would redraw the rows around it.
func table(w io.Writer, header []string, rows [][]string) {
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, strings.Join(header, "\t"))
	for _, r := range rows {
		cells := make([]string, len(r))
		for i, cell := range r {
			cells[i] = visibleLine(cell)
		}

		_, _ = fmt.Fprintln(tw, strings.Join(cells, "\t"))
	}

	_ = tw.Flush()
}

func ago(t *time.Time) string {
	if t == nil || t.IsZero() {
		return "never"
	}

	d := time.Since(*t).Round(time.Second)
	if d < 0 {
		return "in " + span(-d)
	}

	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds ago", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return t.Local().Format("2006-01-02")
	}
}

// span writes a positive duration in its largest whole unit.
func span(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
}

func dash(s string) string {
	if s == "" {
		return "-"
	}

	return s
}
