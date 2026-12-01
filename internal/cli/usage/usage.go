// Package usage holds the error type both binaries use to tell a caller's mistake from a failure,
// and the exit code mapping built on it. It is shared because pkgyard and pkgyard-server each have a cobra root
// and must exit the same way for the same reason.
package usage

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/yousysadmin/pkgyard/internal/core/limitio"
	"github.com/yousysadmin/pkgyard/internal/core/text"
)

// Error marks a failure the caller could have avoided: an unknown flag or command, a stray argument,
// a flag value outside its set. main exits 2 for these and 1 for everything else, so a script can tell
// a typo from a request the server refused.
type Error struct {
	Err error
}

// Error renders the failure for a log or a caller.
func (e *Error) Error() string { return e.Err.Error() }

// Unwrap returns the underlying error, for errors.Is and errors.As.
func (e *Error) Unwrap() error { return e.Err }

// Errorf builds a usage error from a format string.
func Errorf(format string, args ...any) error {
	return &Error{Err: fmt.Errorf(format, args...)}
}

// Reported is a failure the command already printed, in its report, so main says nothing more and still exits 1.
type Reported struct {
	Err error
}

// Error renders the failure for a caller that does print it.
func (e *Reported) Error() string { return e.Err.Error() }

// Unwrap returns the underlying error.
func (e *Reported) Unwrap() error { return e.Err }

// Silent reports whether main should print nothing for err.
func Silent(err error) bool { return is[*Reported](err) }

// ExitCode maps a command's error to the process exit status.
func ExitCode(err error) int {
	switch {
	case err == nil:
		return 0
	case is[*Error](err):
		return 2
	default:
		return 1
	}
}

func is[T error](err error) bool {
	_, ok := errors.AsType[T](err)

	return ok
}

// VersionCmd prints the binary's name and version.
func VersionCmd(name, version string) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the binary version",
		Args:  NoArgs,
		Run: func(cmd *cobra.Command, _ []string) {
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s %s\n", name, version)
		},
	}
}

// Parent is a command that only groups subcommands: it takes no arguments and prints its help.
func Parent(use, short string) *cobra.Command {
	return &cobra.Command{
		Use:   use,
		Short: short,
		Args:  NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
}

// Root is the root command of a binary: its errors are silenced and printed once by main, with cobra printing them
// too every failure reaches the operator twice, and a flag error is a usage error.
func Root(name, short, version string) *cobra.Command {
	cobra.EnableCommandSorting = false

	root := Parent(name, short)
	root.Version = version
	root.SilenceUsage = true
	root.SilenceErrors = true
	root.SetFlagErrorFunc(FlagError)

	return root
}

// Add puts commands under parent in a help group, which the parent must hold already: cobra panics on one it lacks.
func Add(parent *cobra.Command, group string, cmds ...*cobra.Command) {
	for _, c := range cmds {
		c.GroupID = group
	}

	parent.AddCommand(cmds...)
}

// SplitList reads repeated, comma separated flag values into one list, blanks dropped. It is never nil, so a JSON body
// carries [] for none.
func SplitList(in []string) []string {
	out := []string{}
	for _, s := range in {
		for p := range strings.SplitSeq(s, ",") {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
	}

	return out
}

// ShortDuration writes 24h0m0s as 24h and 30m0s as 30m, and leaves 10s.
func ShortDuration(d time.Duration) string { return text.ShortDuration(d) }

// NoArgs is cobra.NoArgs typed as a usage error, so a flag that lost its dashes fails
// the command instead of being ignored.
func NoArgs(cmd *cobra.Command, args []string) error { return Args(cobra.NoArgs)(cmd, args) }

// ExactArgs is cobra.ExactArgs typed as a usage error.
func ExactArgs(n int) cobra.PositionalArgs { return Args(cobra.ExactArgs(n)) }

// Args makes any cobra argument check a usage error, which exits 2 like every other mistake in how a command
// was called.
func Args(check cobra.PositionalArgs) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if err := check(cmd, args); err != nil {
			return &Error{Err: err}
		}

		return nil
	}
}

// FlagError wraps cobra's flag parse failures as usage errors.
func FlagError(_ *cobra.Command, err error) error {
	return &Error{Err: err}
}

// Main runs root as a binary's main: times in UTC, an error printed once as "name: message" unless it was shown
// already, and the exit code exit gives, ExitCode when nil. message words the error, nil prints it as it is.
func Main(root *cobra.Command, name string, message func(error) string, exit func(error) int) {
	time.Local = time.UTC

	err := root.Execute()
	if err == nil {
		return
	}

	if !Silent(err) {
		msg := err.Error()
		if message != nil {
			msg = message(err)
		}

		fmt.Fprintf(os.Stderr, "%s: %s\n", name, msg)
	}

	if exit == nil {
		exit = ExitCode
	}

	os.Exit(exit(err))
}

// ReadArg reads what a file argument names, standard input for -, at most limit bytes.
func ReadArg(stdin io.Reader, path string, limit int64) ([]byte, error) {
	if path == "-" {
		return limitio.ReadAll(stdin, limit)
	}

	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}

	defer func() { _ = f.Close() }()

	return limitio.ReadAll(f, limit)
}
