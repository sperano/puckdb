package cmd

import (
	"context"
	"fmt"
	"io"

	"github.com/sperano/puckdb/internal/config"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// userSetActiveFlagGroups lists the flag groups of user set-active, which
// sets through the API server's GraphQL admin mutation.
var userSetActiveFlagGroups = []*config.FlagGroup{
	&config.AdminTokenClientFlags,
	&config.APIBasicAuthFlags,
	&config.UserTeamLinkFlags,
	&config.UserSetActiveFlags,
}

// memberActiveAPI sets whether a member is active on the API server
// (GraphQLClient).
type memberActiveAPI interface {
	SetMauriceMemberActive(ctx context.Context, instance, email string, active bool) (bool, error)
}

func cmdUserSetActive() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "set-active <email>",
		Short: "Make a member active (or, with --member-active=false, inactive)",
		Long: `Set whether the instance's (--instance) member with the login email
<email> (compared case-insensitively) is active: only active members are in
the email list Cloudflare Access is applied with (access-list), and an
inactive member is never invited. Members start inactive. Run the instance's
Access recipe (then record-access) afterwards for Access to follow. Runs
through the API server's admin GraphQL mutation (--api-server-addr, with
--admin-token or --api-user/--api-password), not the database.`,
		Args:    cobra.ExactArgs(1),
		PreRunE: bindFlagsPreRunE(userSetActiveFlagGroups...),
		RunE: func(cmd *cobra.Command, args []string) error {
			instance, client, err := accessCommandSetup()
			if err != nil {
				return err
			}
			return setMemberActive(cmd.Context(), cmd.OutOrStdout(), client, instance, args[0],
				viper.GetBool(config.FlagMemberActive))
		},
	}
	config.InitFlags(cmd.Flags(), userSetActiveFlagGroups...)
	return cmd
}

// setMemberActive sets whether instance's member email is active and
// reports the change to w.
func setMemberActive(ctx context.Context, w io.Writer, api memberActiveAPI, instance, email string, active bool) error {
	was, err := api.SetMauriceMemberActive(ctx, instance, email, active)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "Member %s of instance %q is %s (was %s).\n",
		email, instance, activeWord(active), activeWord(was))
	return err
}

// activeWord names a member's active value.
func activeWord(active bool) string {
	if active {
		return "active"
	}
	return "inactive"
}
