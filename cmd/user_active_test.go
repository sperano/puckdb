package cmd

import (
	"bytes"
	"fmt"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/config"
	"github.com/sperano/puckdb/internal/fixtures/pgtest"
)

// runSetActiveCommand runs user set-active with args against the API at
// addr and returns its output. Not parallel: it resets viper.
func runSetActiveCommand(t *testing.T, addr string, args ...string) (string, error) {
	t.Helper()
	viper.Reset()
	t.Cleanup(viper.Reset)
	viper.Set(config.FlagAPIServerAddr, addr)
	cmd := cmdUserSetActive()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

// The command makes the member active by default and inactive with
// --member-active=false, through the API.
func TestUserSetActiveCommand_ThroughAPI(t *testing.T) {
	pool := pgtest.Open(t, "app_members", "app_member_access_grants", "app_member_access_applies")
	instance := fmt.Sprintf("access-%d", newMauriceTeamsLeagueID())
	storeMembers(t, pool, instance, "eric@example.com: {name: Eric}\n")
	addr := newMemberAccessAPI(t, pool, instance)
	flags := []string{"--instance", instance, "--admin-token", teamOfferAdminToken}

	out, err := runSetActiveCommand(t, addr, append(flags, "eric@example.com")...)
	require.NoError(t, err)
	assert.Equal(t, fmt.Sprintf("Member eric@example.com of instance %q is active (was inactive).\n", instance), out)

	out, err = runSetActiveCommand(t, addr, append(flags, "--member-active=false", "eric@example.com")...)
	require.NoError(t, err)
	assert.Equal(t, fmt.Sprintf("Member eric@example.com of instance %q is inactive (was active).\n", instance), out)
}

// The command checks --instance before calling the API: an address nothing
// listens on is never reached.
func TestUserSetActiveCommand_RequiresInstance(t *testing.T) {
	_, err := runSetActiveCommand(t, "http://127.0.0.1:1", "eric@example.com")
	require.ErrorIs(t, err, errInstanceRequired)
}
