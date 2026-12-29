package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/sperano/puckdb/internal/config"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// userAccessListFlagGroups lists the flag groups of user access-list, which
// reads through the API server's GraphQL admin query (the root's
// --api-server-addr) and never opens the database itself.
var userAccessListFlagGroups = []*config.FlagGroup{
	&config.AdminTokenClientFlags,
	&config.APIBasicAuthFlags,
	&config.UserTeamLinkFlags,
}

// userRecordAccessFlagGroups lists the flag groups of user record-access,
// which records through the API server's GraphQL admin mutation.
var userRecordAccessFlagGroups = []*config.FlagGroup{
	&config.AdminTokenClientFlags,
	&config.APIBasicAuthFlags,
	&config.UserTeamLinkFlags,
	&config.UserAccessFlags,
}

// errAccessEmailsNotArray is returned when the emails record-access reads
// are not a JSON array of strings (null included).
var errAccessEmailsNotArray = errors.New("the emails must be a JSON array of strings")

// memberAccessAPI exports and records Cloudflare Access email lists on the
// API server (GraphQLClient).
type memberAccessAPI interface {
	MauriceAccessList(ctx context.Context, instance string) ([]string, error)
	RecordMauriceAccess(ctx context.Context, instance string, emails []string) (time.Time, error)
}

func cmdUserAccessList() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "access-list",
		Short: "Print the instance's active member emails for Cloudflare Access, as JSON",
		Long: `Print the login emails of the instance's active members (--instance; see
set-active), lower-cased and sorted, as one JSON array: the email list hollingsworth's recipe applies to the
instance's Cloudflare Access policy. After a successful apply, record the same
array with record-access. Runs through the API server's admin GraphQL query
(--api-server-addr, with --admin-token or --api-user/--api-password), not the
database.`,
		Args:    cobra.NoArgs,
		PreRunE: bindFlagsPreRunE(userAccessListFlagGroups...),
		RunE: func(cmd *cobra.Command, _ []string) error {
			instance, client, err := accessCommandSetup()
			if err != nil {
				return err
			}
			return printAccessList(cmd.Context(), cmd.OutOrStdout(), client, instance)
		},
	}
	config.InitFlags(cmd.Flags(), userAccessListFlagGroups...)
	return cmd
}

func cmdUserRecordAccess() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "record-access",
		Short: "Record the emails Cloudflare Access was just applied with",
		Long: `Record a JSON array of emails (--access-emails-file, else stdin; the output of
access-list) as the set the instance's (--instance) Cloudflare Access policy was
just applied with, replacing the set recorded before. The members admin then
reports an active member Access does not admit yet, or an admitted email with no
member row or of an inactive member, as a pending step, and invitations wait for a pending member. Run it only
after the apply succeeded. Runs through the API server's admin GraphQL mutation
(--api-server-addr, with --admin-token or --api-user/--api-password), not the
database.`,
		Args:    cobra.NoArgs,
		PreRunE: bindFlagsPreRunE(userRecordAccessFlagGroups...),
		RunE: func(cmd *cobra.Command, _ []string) error {
			instance, client, err := accessCommandSetup()
			if err != nil {
				return err
			}
			emails, err := readAccessEmails(viper.GetString(config.FlagAccessEmailsFile), cmd.InOrStdin())
			if err != nil {
				return err
			}
			return recordAccess(cmd.Context(), cmd.OutOrStdout(), client, instance, emails)
		},
	}
	config.InitFlags(cmd.Flags(), userRecordAccessFlagGroups...)
	return cmd
}

// accessCommandSetup reads --instance (required) and the API client.
func accessCommandSetup() (string, *GraphQLClient, error) {
	instance := strings.TrimSpace(viper.GetString(config.FlagInstance))
	if instance == "" {
		return "", nil, errInstanceRequired
	}
	client, err := getGraphQLClient()
	if err != nil {
		return "", nil, err
	}
	return instance, client, nil
}

// printAccessList writes instance's member emails to w as one JSON array.
func printAccessList(ctx context.Context, w io.Writer, api memberAccessAPI, instance string) error {
	emails, err := api.MauriceAccessList(ctx, instance)
	if err != nil {
		return err
	}
	if emails == nil {
		emails = []string{}
	}
	out, err := json.Marshal(emails)
	if err != nil {
		return fmt.Errorf("encode emails: %w", err)
	}
	_, err = fmt.Fprintln(w, string(out))
	return err
}

// readAccessEmails reads the JSON array of emails from path, or from stdin
// when path is empty.
func readAccessEmails(path string, stdin io.Reader) ([]string, error) {
	in := stdin
	if path != "" {
		f, err := os.Open(path)
		if err != nil {
			return nil, fmt.Errorf("--%s: %w", config.FlagAccessEmailsFile, err)
		}
		defer f.Close()
		in = f
	}
	return parseAccessEmails(in)
}

// parseAccessEmails decodes one JSON array of strings from r, refusing
// anything after it but white space: a second value would otherwise be
// dropped and the applied set recorded short.
func parseAccessEmails(r io.Reader) ([]string, error) {
	dec := json.NewDecoder(r)
	var emails *[]string
	if err := dec.Decode(&emails); err != nil {
		return nil, fmt.Errorf("%w: %w", errAccessEmailsNotArray, err)
	}
	if emails == nil {
		return nil, errAccessEmailsNotArray
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: data after the array", errAccessEmailsNotArray)
	}
	return *emails, nil
}

// recordAccess records emails as instance's applied set and reports it to w.
func recordAccess(ctx context.Context, w io.Writer, api memberAccessAPI, instance string, emails []string) error {
	at, err := api.RecordMauriceAccess(ctx, instance, emails)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "Recorded Cloudflare Access on instance %q as applied at %s with the %d email(s) given.\n",
		instance, at.UTC().Format(time.RFC3339), len(emails))
	return err
}
