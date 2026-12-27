package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"text/tabwriter"
	"time"

	"github.com/sperano/puckdb/internal/appuser"
	"github.com/sperano/puckdb/internal/config"
	"github.com/sperano/puckdb/internal/memberinvite"
	"github.com/sperano/puckdb/internal/notify"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// userSendInvitesFlagGroups lists every flag group `user send-invites`
// exposes.
var userSendInvitesFlagGroups = []*config.FlagGroup{
	&config.PostgresFlags,
	&config.UserTeamLinkFlags,
	&config.SMTPFlags,
	&config.UserSendInvitesFlags,
}

func cmdUserSendInvites() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "send-invites",
		Short: "Email members marked send_invite an invitation, once",
		Long: `Email every entry of the members file (--maurice-members) with send_invite: true
an invitation to the instance (--instance) at --invite-url, unless one was
already sent to them for that instance (app_member_invites). Each sent
invitation is recorded; one the SMTP server refuses is not, so the next run
tries it again, and the command exits non-zero once every other invitee was
tried. --invite-dry-run lists who was invited and who would be, sending
nothing.`,
		Args:    cobra.NoArgs,
		PreRunE: bindFlagsPreRunE(userSendInvitesFlagGroups...),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runUserSendInvites(cmd.Context(), cmd.OutOrStdout())
		},
	}
	config.InitFlags(cmd.Flags(), userSendInvitesFlagGroups...)
	return cmd
}

// sendInvitesSettings are the settings of one `user send-invites` run.
type sendInvitesSettings struct {
	instance    string
	membersPath string
	url         string
	from        string
	dryRun      bool
	smtp        notify.SMTPConfig
}

func sendInvitesSettingsFromFlags() sendInvitesSettings {
	return sendInvitesSettings{
		instance:    viper.GetString(config.FlagInstance),
		membersPath: viper.GetString(config.FlagMauriceMembers),
		url:         viper.GetString(config.FlagInviteURL),
		from:        viper.GetString(config.FlagSMTPFrom),
		dryRun:      viper.GetBool(config.FlagInviteDryRun),
		smtp:        smtpConfigFromFlags(),
	}
}

// validate refuses a run missing a required setting; the SMTP settings are
// required only to send.
func (s sendInvitesSettings) validate() error {
	var errs []error
	if s.instance == "" {
		errs = append(errs, fmt.Errorf("--%s is required", config.FlagInstance))
	}
	if s.membersPath == "" {
		errs = append(errs, fmt.Errorf("--%s is required", config.FlagMauriceMembers))
	}
	if err := memberinvite.ValidateURL(s.url); err != nil {
		errs = append(errs, fmt.Errorf("--%s: %w", config.FlagInviteURL, err))
	}
	if !s.dryRun {
		if err := s.smtp.Validate(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func runUserSendInvites(ctx context.Context, out io.Writer) error {
	settings := sendInvitesSettingsFromFlags()
	if err := settings.validate(); err != nil {
		return err
	}
	members, err := appuser.LoadMembers(settings.membersPath)
	if err != nil {
		return err
	}
	invitees := members.Invitees()
	if len(invitees) == 0 {
		_, err := fmt.Fprintf(out, "No entry of %s has send_invite: true.\n", settings.membersPath)
		return err
	}
	pool, err := openPGXPool(ctx)
	if err != nil {
		return fmt.Errorf("open database pool: %w", err)
	}
	defer pool.Close()
	inviter := memberinvite.Inviter{
		Store:    memberinvite.NewPGStore(pool),
		Mail:     func(ctx context.Context, e notify.Email) error { return notify.Send(ctx, settings.smtp, e) },
		Instance: settings.instance,
		URL:      settings.url,
		From:     settings.from,
		Now:      time.Now,
	}
	return sendInvites(ctx, out, inviter, invitees, settings.dryRun)
}

// sendInvites runs (or, with dryRun, previews) the invitations and prints
// their outcomes; it fails when one could not be sent.
func sendInvites(ctx context.Context, out io.Writer, inviter memberinvite.Inviter, invitees []appuser.Invitee, dryRun bool) error {
	run := inviter.Send
	if dryRun {
		run = inviter.Preview
	}
	outcomes, runErr := run(ctx, invitees)
	if err := printInviteOutcomes(out, outcomes); err != nil {
		return errors.Join(runErr, err)
	}
	if runErr != nil {
		return runErr
	}
	if failed := memberinvite.Failed(outcomes); failed > 0 {
		return fmt.Errorf("%d of %d invitations could not be sent; see the table above", failed, len(outcomes))
	}
	return nil
}

// noInviteTime fills the SENT_AT column of an invite not sent.
const noInviteTime = "-"

func printInviteOutcomes(w io.Writer, outcomes []memberinvite.Outcome) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "EMAIL\tNAME\tSTATUS\tSENT_AT\tERROR")
	for _, o := range outcomes {
		sentAt := noInviteTime
		if !o.SentAt.IsZero() {
			sentAt = o.SentAt.UTC().Format(time.RFC3339)
		}
		errText := ""
		if o.Err != nil {
			errText = o.Err.Error()
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", o.Invitee.Email, o.Invitee.Name, o.Status, sentAt, errText)
	}
	return tw.Flush()
}
