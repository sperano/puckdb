package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sperano/puckdb/internal/appuser"
	"github.com/sperano/puckdb/internal/config"
	"github.com/sperano/puckdb/internal/memberadmin"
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
	&config.MauriceAccessFlags,
}

func cmdUserSendInvites() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "send-invites",
		Short: "Email members marked invite an invitation, once unless resent",
		Long: `Email every member of the instance (--instance) marked invite (app_members, see
import-members) an invitation to the instance at --invite-url, unless one was
already sent to them for that instance (app_member_invites); --invite-resend
names members to send it again. Each sent invitation is recorded (first and
last send, count); one the SMTP server refuses is not, so the next run tries
it again, and the command exits non-zero once every other invitee was tried.
--language picks the invitation's language: fr or en (that template alone) or
both (the default: the French then the English template, as one mail).
--invite-dry-run lists who was invited and who would be, sending nothing. An
inactive member (see set-active) is not invited, even with --invite-resend. On an
instance --maurice-access-recipes lists, a member Cloudflare Access does not
admit yet (not in the set record-access recorded) is not invited, even with
--invite-resend: the command names them and the recipe to run first.`,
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
	instance string
	url      string
	from     string
	dryRun   bool
	// resend holds the lower-case login emails to invite again.
	resend map[string]bool
	smtp   notify.SMTPConfig
	// language is --language as given, parsed by validate.
	language string
	// recipes is --maurice-access-recipes as given, parsed by validate.
	recipes string
}

func sendInvitesSettingsFromFlags() sendInvitesSettings {
	return sendInvitesSettings{
		instance: strings.TrimSpace(viper.GetString(config.FlagInstance)),
		url:      viper.GetString(config.FlagInviteURL),
		from:     viper.GetString(config.FlagSMTPFrom),
		dryRun:   viper.GetBool(config.FlagInviteDryRun),
		resend:   parseResend(viper.GetString(config.FlagInviteResend)),
		smtp:     smtpConfigFromFlags(),
		recipes:  viper.GetString(config.FlagMauriceAccessRecipes),
		language: viper.GetString(config.FlagInviteLanguage),
	}
}

// parseResend reads a comma-separated list of login emails, lower-cased as
// members are compared; empty items are skipped.
func parseResend(list string) map[string]bool {
	resend := map[string]bool{}
	for item := range strings.SplitSeq(list, ",") {
		if email := strings.ToLower(strings.TrimSpace(item)); email != "" {
			resend[email] = true
		}
	}
	return resend
}

// validate refuses a run missing a required setting; the SMTP settings are
// required only to send.
func (s sendInvitesSettings) validate() error {
	var errs []error
	if s.instance == "" {
		errs = append(errs, fmt.Errorf("--%s is required", config.FlagInstance))
	}
	if err := memberinvite.ValidateURL(s.url); err != nil {
		errs = append(errs, fmt.Errorf("--%s: %w", config.FlagInviteURL, err))
	}
	if !s.dryRun {
		if err := s.smtp.Validate(); err != nil {
			errs = append(errs, err)
		}
	}
	if _, err := s.accessRecipes(); err != nil {
		errs = append(errs, err)
	}
	if _, err := s.choice(); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// choice parses s.language (--language).
func (s sendInvitesSettings) choice() (memberinvite.Choice, error) {
	choice, err := memberinvite.ParseChoice(s.language)
	if err != nil {
		return "", fmt.Errorf("--%s: %w", config.FlagInviteLanguage, err)
	}
	return choice, nil
}

// accessRecipes parses s.recipes (--maurice-access-recipes).
func (s sendInvitesSettings) accessRecipes() (memberadmin.AccessRecipes, error) {
	recipes, err := memberadmin.ParseAccessRecipes(s.recipes)
	if err != nil {
		return nil, fmt.Errorf("--%s: %w", config.FlagMauriceAccessRecipes, err)
	}
	return recipes, nil
}

func runUserSendInvites(ctx context.Context, out io.Writer) error {
	settings := sendInvitesSettingsFromFlags()
	if err := settings.validate(); err != nil {
		return err
	}
	pool, err := openPGXPool(ctx)
	if err != nil {
		return fmt.Errorf("open database pool: %w", err)
	}
	defer pool.Close()
	mail := func(ctx context.Context, e notify.Email) error { return notify.Send(ctx, settings.smtp, e) }
	return sendInstanceInvites(ctx, out, pool, settings, mail)
}

// sendInstanceInvites sends (or previews) the invitations of the members of
// settings.instance marked invite, through mail.
func sendInstanceInvites(ctx context.Context, out io.Writer, pool *pgxpool.Pool, settings sendInvitesSettings,
	mail memberinvite.Mailer,
) error {
	members, err := instanceMembers(ctx, pool, settings.instance)
	if err != nil {
		return err
	}
	invitees := members.Invitees()
	if err := checkResend(settings.resend, invitees); err != nil {
		return err
	}
	if len(invitees) == 0 {
		_, err := fmt.Fprintf(out, "No member of instance %s is marked invite.\n", settings.instance)
		return err
	}
	invitees, err = withoutInactive(out, members, invitees)
	if err != nil || len(invitees) == 0 {
		return err
	}
	invitees, err = withoutPendingAccess(ctx, out, pool, settings, members, invitees)
	if err != nil || len(invitees) == 0 {
		return err
	}
	language, err := settings.choice()
	if err != nil {
		return err
	}
	inviter := memberinvite.Inviter{
		Store:    memberinvite.NewPGStore(pool),
		Mail:     mail,
		Instance: settings.instance,
		URL:      settings.url,
		From:     settings.from,
		Now:      time.Now,
		Language: language,
	}
	return sendInvites(ctx, out, inviter, invitees, settings.resend, settings.dryRun)
}

// instanceMembers reads the members of instance.
func instanceMembers(ctx context.Context, pool *pgxpool.Pool, instance string) (appuser.Members, error) {
	store, err := appuser.NewPGStore(pool, instance, appuser.SessionIdleTimeout)
	if err != nil {
		return appuser.Members{}, err
	}
	return store.Members(ctx)
}

// withoutInactive drops the inactive invitees, naming them on out.
func withoutInactive(out io.Writer, members appuser.Members, invitees []appuser.Invitee) ([]appuser.Invitee, error) {
	var kept []appuser.Invitee
	var held []string
	for _, invitee := range invitees {
		if member, _ := members.Lookup(invitee.Email); !member.Active {
			held = append(held, invitee.Email)
			continue
		}
		kept = append(kept, invitee)
	}
	if len(held) > 0 {
		if _, err := fmt.Fprintf(out, "Not invited, inactive (make them active with user set-active first): %s\n",
			strings.Join(held, ", ")); err != nil {
			return nil, err
		}
	}
	return kept, nil
}

// withoutPendingAccess drops, on an instance --maurice-access-recipes
// gates, the invitees Cloudflare Access does not admit yet, naming them and
// the recipe to run on out; other instances' invitees are returned as is.
func withoutPendingAccess(ctx context.Context, out io.Writer, pool *pgxpool.Pool, settings sendInvitesSettings,
	members appuser.Members, invitees []appuser.Invitee,
) ([]appuser.Invitee, error) {
	recipes, err := settings.accessRecipes()
	if err != nil {
		return nil, err
	}
	recipe, gated := recipes.Recipe(settings.instance)
	if !gated {
		return invitees, nil
	}
	grants, err := memberadmin.NewPGStore(pool).AccessGrants(ctx, settings.instance)
	if err != nil {
		return nil, err
	}
	pending := memberadmin.PendingAccess(recipe, members, grants)
	var kept []appuser.Invitee
	var held []string
	for _, invitee := range invitees {
		if pending[invitee.Email] {
			held = append(held, invitee.Email)
			continue
		}
		kept = append(kept, invitee)
	}
	if len(held) > 0 {
		if _, err := fmt.Fprintf(out, "Not invited, Cloudflare Access does not admit them yet (run %s first): %s\n",
			recipe, strings.Join(held, ", ")); err != nil {
			return nil, err
		}
	}
	return kept, nil
}

// checkResend refuses a resend of anyone but an invitee, sorted for a stable
// message.
func checkResend(resend map[string]bool, invitees []appuser.Invitee) error {
	var unknown []string
	for email := range resend {
		if !slices.ContainsFunc(invitees, func(in appuser.Invitee) bool { return in.Email == email }) {
			unknown = append(unknown, email)
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	slices.Sort(unknown)
	return fmt.Errorf("--%s: not a member marked invite: %s", config.FlagInviteResend, strings.Join(unknown, ", "))
}

// sendInvites runs (or, with dryRun, previews) the invitations and prints
// their outcomes; it fails when one could not be sent.
func sendInvites(ctx context.Context, out io.Writer, inviter memberinvite.Inviter, invitees []appuser.Invitee,
	resend map[string]bool, dryRun bool,
) error {
	run := inviter.Send
	if dryRun {
		run = inviter.Preview
	}
	outcomes, runErr := run(ctx, invitees, resend)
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

// noInviteTime fills the SENT_AT column of a member never invited (or whose
// invite failed).
const noInviteTime = "-"

func printInviteOutcomes(w io.Writer, outcomes []memberinvite.Outcome) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "EMAIL\tNAME\tSTATUS\tSENT_AT\tSENDS\tERROR")
	for _, o := range outcomes {
		sentAt := noInviteTime
		if !o.SentAt.IsZero() {
			sentAt = o.SentAt.UTC().Format(time.RFC3339)
		}
		errText := ""
		if o.Err != nil {
			errText = o.Err.Error()
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%d\t%s\n", o.Invitee.Email, o.Invitee.Name, o.Status, sentAt, o.Sends, errText)
	}
	return tw.Flush()
}
