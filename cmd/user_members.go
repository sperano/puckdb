package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sperano/puckdb/internal/appuser"
	"github.com/sperano/puckdb/internal/config"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// userImportMembersFlagGroups lists every flag group `user import-members`
// exposes.
var userImportMembersFlagGroups = []*config.FlagGroup{
	&config.PostgresFlags,
	&config.UserTeamLinkFlags,
	&config.UserImportMembersFlags,
}

func cmdUserImportMembers() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "import-members",
		Short: "Import a members file into the instance's members",
		Long: `Read a members file (--maurice-members, the YAML the api's deprecated flag of
the same name takes, parsed as strictly) and store its entries as the
members of the instance (--instance) in app_members, in one transaction: a
new login email is added, a stored one takes the file's name, yahoo_email,
send_invite (as invite) and active. An entry without a yahoo_email is stored
with its login email as the Yahoo email. An entry without active adds an
inactive member and leaves a stored member's as it is (ACTIVE shows
(unchanged)); only active members are admitted by Cloudflare Access
(access-list) and invited. Members the file does not list stay. Running it
again with the same file changes nothing.`,
		Args:    cobra.NoArgs,
		PreRunE: bindFlagsPreRunE(userImportMembersFlagGroups...),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runUserImportMembers(cmd.Context(), cmd.OutOrStdout())
		},
	}
	config.InitFlags(cmd.Flags(), userImportMembersFlagGroups...)
	return cmd
}

func runUserImportMembers(ctx context.Context, out io.Writer) error {
	instance := strings.TrimSpace(viper.GetString(config.FlagInstance))
	path := strings.TrimSpace(viper.GetString(config.FlagMauriceMembers))
	var errs []error
	if instance == "" {
		errs = append(errs, fmt.Errorf("--%s is required", config.FlagInstance))
	}
	if path == "" {
		errs = append(errs, fmt.Errorf("--%s is required", config.FlagMauriceMembers))
	}
	if err := errors.Join(errs...); err != nil {
		return err
	}
	members, err := appuser.LoadMembers(path)
	if err != nil {
		return err
	}
	pool, err := openPGXPool(ctx)
	if err != nil {
		return fmt.Errorf("open database pool: %w", err)
	}
	defer pool.Close()
	return importMembers(ctx, out, pool, instance, members)
}

// importMembers stores members as instance's members and prints the result.
func importMembers(ctx context.Context, out io.Writer, pool *pgxpool.Pool, instance string, members appuser.Members) error {
	store, err := appuser.NewPGStore(pool, instance, appuser.SessionIdleTimeout)
	if err != nil {
		return err
	}
	imported, err := store.ImportMembers(ctx, members)
	if err != nil {
		return err
	}
	return printImportedMembers(out, instance, imported)
}

// activeUnstated fills the ACTIVE column of an entry that does not state
// active: a new member is added inactive, a stored one keeps its value.
const activeUnstated = "(unchanged)"

func printImportedMembers(w io.Writer, instance string, imported []appuser.ImportedMember) error {
	if len(imported) == 0 {
		_, err := fmt.Fprintf(w, "The members file has no entry; nothing imported into instance %s.\n", instance)
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "EMAIL\tNAME\tYAHOO_EMAIL\tINVITE\tACTIVE\tSTATUS")
	for _, m := range imported {
		active := activeUnstated
		if m.ActiveGiven {
			active = strconv.FormatBool(m.Active)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%t\t%s\t%s\n", m.Email, m.Name, m.YahooEmail, m.Invite, active, m.Status)
	}
	return tw.Flush()
}
