package cli

import (
	"bufio"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/yousysadmin/pkgyard/internal/cli/prompt"
	"github.com/yousysadmin/pkgyard/internal/cli/usage"
	usermodel "github.com/yousysadmin/pkgyard/internal/models/user"
)

func newUserCmd() *cobra.Command {
	var f remoteFlags
	cmd := usage.Parent("user", "Manage console accounts (administrators)")
	f.bind(cmd)

	cmd.AddCommand(
		newUserListCmd(&f),
		newUserCreateCmd(&f),
		newUserSetCmd(&f),
		newUserResetSecondFactorCmd(&f),
		deleteCmd(&f, "delete", "email", "Delete an account", "/api/v1/users/", userRef),
	)

	return cmd
}

func newUserListCmd(f *remoteFlags) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List accounts",
		Args:  usage.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := f.client()
			if err != nil {
				return err
			}

			users, err := listAll[*usermodel.User](cmd.Context(), c, "/api/v1/users", "users")
			if err != nil {
				return err
			}

			if f.asJSON {
				return printJSON(cmd.OutOrStdout(), users)
			}

			rows := make([][]string, 0, len(users))
			for _, u := range users {
				u.Normalize()
				rows = append(rows, []string{u.Email, u.Role, u.AccountType, secondFactors(u), yesNo(u.Disabled), ago(u.LastLoginAt)})
			}

			table(cmd.OutOrStdout(), []string{"EMAIL", "ROLE", "SIGNS IN", "SECOND FACTOR", "DISABLED", "LAST LOGIN"}, rows)

			return nil
		},
	}
}

func newUserCreateCmd(f *remoteFlags) *cobra.Command {
	var password, role string
	create := &cobra.Command{
		Use:   "create <email>",
		Short: "Create an account, the password prompted for unless --password is given",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := f.client()
			if err != nil {
				return err
			}

			// Prompted, so it stays out of ps and the shell history.
			if password == "" {
				p, err := prompt.ReadSecret(cmd, bufio.NewReader(cmd.InOrStdin()), "initial password: ")
				if err != nil {
					return err
				}

				password = p
			}

			body := map[string]any{"email": args[0], "password": password, "role": role}
			u, err := get[*usermodel.User](cmd.Context(), c, "POST", "/api/v1/users", body, "user")
			if err != nil {
				return err
			}

			return printUser(cmd, f.asJSON, u)
		},
	}
	create.Flags().StringVar(&password, "password", "", "initial password, 12 characters to 72 bytes")
	create.Flags().StringVar(&role, "role", "member", "admin, or member who gets what projects give")

	return create
}

func newUserSetCmd(f *remoteFlags) *cobra.Command {
	var password, setRole string
	var disabled bool
	set := &cobra.Command{
		Use:   "set <email>",
		Short: "Change an account's password, role or disabled flag",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := f.client()
			if err != nil {
				return err
			}

			body := map[string]any{}
			if password != "" {
				body["password"] = password
			}

			if setRole != "" {
				body["role"] = setRole
			}

			if cmd.Flags().Changed("disabled") {
				body["disabled"] = disabled
			}

			if len(body) == 0 {
				return usage.Errorf("nothing to change")
			}

			id, err := userRef(cmd.Context(), c, args[0])
			if err != nil {
				return err
			}

			u, err := get[*usermodel.User](cmd.Context(), c, "PATCH", "/api/v1/users/"+id, body, "user")
			if err != nil {
				return err
			}

			return printUser(cmd, f.asJSON, u)
		},
	}
	set.Flags().StringVar(&password, "password", "", "new password")
	set.Flags().StringVar(&setRole, "role", "", "admin or member")
	set.Flags().BoolVar(&disabled, "disabled", false, "refuse sign-in, --disabled=false enables again")

	return set
}

func newUserResetSecondFactorCmd(f *remoteFlags) *cobra.Command {
	return &cobra.Command{
		Use:   "reset-second-factor <email>",
		Short: "Remove an account's authenticator, passkeys and recovery codes, for one who lost them all",
		Long: `Reset-second-factor leaves the account with its password alone and ends
its sessions. With auth.require_second_factor on, the person enrols a new
one at the next sign-in. Your own account is reset on your account page.`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := f.client()
			if err != nil {
				return err
			}

			id, err := userRef(cmd.Context(), c, args[0])
			if err != nil {
				return err
			}

			u, err := get[*usermodel.User](cmd.Context(), c, "PATCH", "/api/v1/users/"+id, map[string]any{"reset_second_factor": true}, "user")
			if err != nil {
				return err
			}

			return printUser(cmd, f.asJSON, u)
		},
	}
}

// secondFactors names what the account holds, - for nothing.
func secondFactors(u *usermodel.User) string {
	var out []string
	if u.TOTPEnabled {
		out = append(out, "authenticator")
	}

	if u.Passkeys > 0 {
		out = append(out, fmt.Sprintf("%d passkey(s)", u.Passkeys))
	}

	if len(out) == 0 {
		return "-"
	}

	return strings.Join(out, ", ")
}

func printUser(cmd *cobra.Command, asJSON bool, u *usermodel.User) error {
	if asJSON || u == nil {
		return printJSON(cmd.OutOrStdout(), u)
	}

	u.Normalize()
	printLine(cmd.OutOrStdout(), "%s  %s  second factor %s%s\n", u.Email, u.Role, secondFactors(u), map[bool]string{true: "  disabled"}[u.Disabled])

	return nil
}
