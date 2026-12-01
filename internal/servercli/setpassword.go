package servercli

import (
	"bufio"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/yousysadmin/pkgyard/internal/cli/prompt"
	"github.com/yousysadmin/pkgyard/internal/cli/usage"
	"github.com/yousysadmin/pkgyard/internal/core/ids"
	"github.com/yousysadmin/pkgyard/internal/domain/auth"
	usermodel "github.com/yousysadmin/pkgyard/internal/models/user"
)

// set-password exists because the console cannot help an operator who is locked out of it.
// On an account that does not exist it creates an administrator, which is also how the first account is made when
// no bootstrap credentials were configured.
func newSetPasswordCmd() *cobra.Command {
	var email, password string
	var resetFactor bool
	cmd := &cobra.Command{
		Use:   "set-password",
		Short: "Set an account's password, creating an administrator if it does not exist",
		Args:  usage.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			email = strings.ToLower(strings.TrimSpace(email))
			if email == "" {
				return usage.Errorf("--email is required")
			}

			if password == "" {
				p, err := prompt.ReadSecret(cmd, bufio.NewReader(cmd.InOrStdin()), "new password: ")
				if err != nil {
					return err
				}

				password = p
			}

			if err := auth.CheckPassword(password); err != nil {
				return usage.Errorf("%v", err)
			}

			rt, err := openStore(cmd, false)
			if err != nil {
				return err
			}

			defer func() { _ = rt.DB.Close() }()

			hash, err := auth.HashPassword(password)
			if err != nil {
				return err
			}

			u, err := rt.Store.User.Get(cmd.Context(), email)
			if err != nil {
				return err
			}

			created := false
			if u == nil {
				u = &usermodel.User{ID: ids.New(), Email: email, Role: usermodel.RoleAdmin}
				created = true
			}

			u.PasswordHash = hash
			u.Disabled = false
			u.AccountType = usermodel.AccountLocal
			if err := rt.Store.User.Put(cmd.Context(), u); err != nil {
				return err
			}

			if resetFactor {
				if err := rt.Store.User.ResetSecondFactor(cmd.Context(), u.ID); err != nil {
					return err
				}

				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "second factor removed from %s\n", email)
			}

			if _, err := rt.Store.Session.RevokeAll(cmd.Context(), u.ID); err != nil {
				return err
			}

			if created {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "created administrator %s\n", email)
			} else {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "password set for %s, every session ended\n", email)
			}

			return nil
		},
	}
	cmd.Flags().StringVar(&email, "email", "", "account email")
	cmd.Flags().StringVar(&password, "password", "", "new password, 12 characters to 72 bytes, prompted when absent")
	cmd.Flags().BoolVar(&resetFactor, "reset-second-factor", false, "also remove the account's authenticator, passkeys and recovery codes")

	return cmd
}
