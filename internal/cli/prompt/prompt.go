// Package prompt reads what an operator types at a terminal, a line or a password without echo, shared by pkgyard and
// pkgyard-server so neither imports the other's code.
package prompt

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"
)

// ReadSecret prompts and reads a line without echo from a terminal, or a plain line from anything else.
func ReadSecret(cmd *cobra.Command, in *bufio.Reader, prompt string) (string, error) {
	// Prompts on stderr, stdout stays the answer a script reads.
	_, _ = fmt.Fprint(cmd.ErrOrStderr(), prompt)
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		line, err := in.ReadString('\n')
		if err != nil && line == "" {
			return "", err
		}

		// Only the line end goes, a password may end in a space.
		return strings.TrimRight(line, "\r\n"), nil
	}

	raw, err := term.ReadPassword(int(os.Stdin.Fd()))
	_, _ = fmt.Fprintln(cmd.ErrOrStderr())

	return string(raw), err
}
