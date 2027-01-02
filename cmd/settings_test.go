package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/sperano/puckdb/internal/appuser"
	"github.com/sperano/puckdb/internal/cache"
	"github.com/sperano/puckdb/internal/config"
	"github.com/sperano/puckdb/internal/database"
	"github.com/sperano/puckdb/internal/graph"
	"github.com/sperano/puckdb/internal/httpx"
	"github.com/sperano/puckdb/internal/maurice"
	"github.com/sperano/puckdb/internal/memberadmin"
	"github.com/sperano/puckdb/internal/notify"
	"github.com/sperano/puckdb/internal/temporal"
	"github.com/sperano/puckdb/internal/worker/shared"
	flag "github.com/spf13/pflag"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// boundViper registers groups on a fresh flag set and binds them to a
// fresh viper, as the commands do with the global one. args are parsed as
// command-line flags.
func boundViper(t *testing.T, args []string, groups ...*config.FlagGroup) *viper.Viper {
	t.Helper()
	flags := flag.NewFlagSet(t.Name(), flag.ContinueOnError)
	config.InitFlags(flags, groups...)
	require.NoError(t, flags.Parse(args))
	v := viper.New()
	for _, group := range groups {
		for _, f := range group.Flags {
			require.NoError(t, v.BindPFlag(f.Name, flags.Lookup(f.Name)))
		}
	}
	return v
}

func TestDatabaseConfigFrom(t *testing.T) {
	t.Parallel()
	t.Run("flag defaults keep the current pool sizing", func(t *testing.T) {
		t.Parallel()
		got := databaseConfigFrom(boundViper(t, nil, &config.PostgresFlags))
		assert.Equal(t, database.DefaultPoolOptions(), got.Pool)
		assert.Equal(t, database.PoolOptions{MaxConns: 5, MinConns: 2, MaxConnLifetime: 5 * time.Minute}, got.Pool)
		assert.Equal(t, database.ConnConfig{
			Host: "localhost", Port: 5432, User: "puckdb", Database: "puckdb",
			SSLMode: "disable", TimeZone: "America/Los_Angeles",
		}, got.Conn)
	})
	t.Run("flags override", func(t *testing.T) {
		t.Parallel()
		v := boundViper(t, []string{
			"--postgres-host=vhost", "--postgres-port=6543", "--postgres-user=vuser",
			"--postgres-password=v%pass", "--postgres-database=vdb", "--postgres-ssl-mode=verify-full",
			"--postgres-time-zone=America/Toronto", "--postgres-max-open-conns=9", "--postgres-max-idle-conns=4",
		}, &config.PostgresFlags)
		assert.Equal(t, database.Config{
			Conn: database.ConnConfig{
				Host: "vhost", Port: 6543, User: "vuser", Password: "v%pass", Database: "vdb",
				SSLMode: "verify-full", TimeZone: "America/Toronto",
			},
			Pool: database.PoolOptions{MaxConns: 9, MinConns: 4, MaxConnLifetime: config.DefaultDBConnMaxLifetime},
		}, databaseConfigFrom(v))
	})
}

func TestTemporalOptionsFrom(t *testing.T) {
	t.Parallel()
	t.Run("flag defaults keep the current settings", func(t *testing.T) {
		t.Parallel()
		got := temporalOptionsFrom(boundViper(t, nil, &config.TemporalFlags))
		assert.Equal(t, temporal.DefaultOptions(), got)
		assert.Equal(t, temporal.Options{HostPort: "localhost:7233", Namespace: "puckdb"}, got)
	})
	t.Run("flags override", func(t *testing.T) {
		t.Parallel()
		v := boundViper(t, []string{"--temporal-hostport=temporal:7233", "--temporal-namespace=staging"}, &config.TemporalFlags)
		assert.Equal(t, temporal.Options{HostPort: "temporal:7233", Namespace: "staging"}, temporalOptionsFrom(v))
	})
}

func TestRedisOptionsFrom(t *testing.T) {
	t.Parallel()
	t.Run("flag defaults keep the current settings", func(t *testing.T) {
		t.Parallel()
		assert.Equal(t, cache.DefaultOptions(), redisOptionsFrom(boundViper(t, nil, &config.RedisFlags)))
	})
	t.Run("flags override", func(t *testing.T) {
		t.Parallel()
		v := boundViper(t, []string{"--redis-url=redis:6379", "--redis-password=pw", "--redis-db=4"}, &config.RedisFlags)
		assert.Equal(t, cache.Options{Addr: "redis:6379", Password: "pw", DB: 4}, redisOptionsFrom(v))
	})
}

func TestDataPathFrom(t *testing.T) {
	t.Parallel()
	assert.Empty(t, dataPathFrom(boundViper(t, nil, &config.DataPathFlags)))
	assert.Equal(t, "/data", dataPathFrom(boundViper(t, []string{"--data-path=/data"}, &config.DataPathFlags)))
}

func TestYahooAuthFrom(t *testing.T) {
	t.Parallel()
	v := boundViper(t, []string{
		"--yahoo-oauth2-client-id=id", "--yahoo-oauth2-client-secret=secret", "--public-url=https://puck.example",
	}, &config.YahooOAuth2Flags)
	assert.Equal(t, httpx.YahooAuth{ClientID: "id", ClientSecret: "secret", PublicURL: "https://puck.example"}, yahooAuthFrom(v))
}

func TestAdminAuthFrom(t *testing.T) {
	t.Parallel()
	assert.Equal(t, graph.AdminAuth{Group: "puckdb-admins"}, adminAuthFrom(boundViper(t, nil, &config.AdminAuthFlags)))
	v := boundViper(t, []string{"--admin-group=ops", "--admin-token=s3cr3t"}, &config.AdminAuthFlags)
	assert.Equal(t, graph.AdminAuth{Group: "ops", Token: "s3cr3t"}, adminAuthFrom(v))
}

func TestMauriceReportingFrom(t *testing.T) {
	t.Parallel()
	groups := []*config.FlagGroup{&config.MauriceReportingFlags, &config.AdminAuthFlags, &config.AppSessionFlags}
	assert.Equal(t, graph.ReportingAuth{Provider: appuser.ProviderAuthentik, Group: config.DefaultAdminGroup},
		mauriceReportingFrom(boundViper(t, nil, groups...)), "off by default")
	v := boundViper(t, []string{"--maurice-reporting-enabled", "--admin-group=ops", "--auth-provider=cloudflare"}, groups...)
	assert.Equal(t, graph.ReportingAuth{Enabled: true, Provider: appuser.ProviderCloudflare, Group: "ops"}, mauriceReportingFrom(v))
}

func TestAppAuthFrom(t *testing.T) {
	t.Parallel()
	assert.Equal(t, appuser.AuthConfig{Provider: appuser.ProviderAuthentik},
		appAuthFrom(boundViper(t, nil, &config.AppSessionFlags)), "Authentik stays the default")
	v := boundViper(t, []string{
		"--auth-provider=cloudflare", "--cloudflare-access-team-domain= team.cloudflareaccess.com ", "--cloudflare-access-aud=aud-tag",
	}, &config.AppSessionFlags)
	assert.Equal(t, appuser.AuthConfig{
		Provider:   appuser.ProviderCloudflare,
		Cloudflare: appuser.CloudflareAccessConfig{TeamDomain: "team.cloudflareaccess.com", Audience: "aud-tag"},
	}, appAuthFrom(v))
}

func TestMauriceMembersFrom(t *testing.T) {
	t.Parallel()
	members, err := mauriceMembersFrom(boundViper(t, nil, &config.AppSessionFlags))
	require.NoError(t, err)
	assert.Equal(t, 0, members.Len(), "no file by default")

	dir := t.TempDir()
	good := filepath.Join(dir, "members.yaml")
	require.NoError(t, os.WriteFile(good, []byte("jean@example.com: {name: Jean, yahoo_email: jean@yahoo.ca}\n"), 0o600))
	members, err = mauriceMembersFrom(boundViper(t, []string{"--maurice-members= " + good + " "}, &config.AppSessionFlags))
	require.NoError(t, err)
	member, ok := members.Lookup("jean@example.com")
	require.True(t, ok)
	assert.Equal(t, appuser.Member{Name: "Jean", YahooEmail: "jean@yahoo.ca"}, member)

	bad := filepath.Join(dir, "bad.yaml")
	require.NoError(t, os.WriteFile(bad, []byte("jean: {}\n"), 0o600))
	_, err = mauriceMembersFrom(boundViper(t, []string{"--maurice-members=" + bad}, &config.AppSessionFlags))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "--maurice-members: members file "+bad)

	_, err = mauriceMembersFrom(boundViper(t, []string{"--maurice-members=" + filepath.Join(dir, "missing.yaml")}, &config.AppSessionFlags))
	require.ErrorIs(t, err, os.ErrNotExist, "a named file that is missing fails startup")
}

func TestYahooRateLimitFrom(t *testing.T) {
	t.Parallel()
	t.Run("flag defaults keep the current settings", func(t *testing.T) {
		t.Parallel()
		got, err := yahooRateLimitFrom(boundViper(t, nil, &config.YahooRateLimitFlags))
		require.NoError(t, err)
		assert.Equal(t, shared.DefaultYahooRateLimit(), got)
		assert.Equal(t, shared.YahooRateLimit{PerSecond: 2, Burst: 2, MaxWait: 2 * time.Minute}, got)
	})
	t.Run("flags override", func(t *testing.T) {
		t.Parallel()
		v := boundViper(t, []string{"--yahoo-rate-limit=1.5", "--yahoo-rate-burst=3", "--yahoo-rate-max-wait=45"}, &config.YahooRateLimitFlags)
		got, err := yahooRateLimitFrom(v)
		require.NoError(t, err)
		assert.Equal(t, shared.YahooRateLimit{PerSecond: 1.5, Burst: 3, MaxWait: 45 * time.Second}, got)
	})
	t.Run("largest max wait a Duration holds", func(t *testing.T) {
		t.Parallel()
		v := boundViper(t, []string{"--yahoo-rate-max-wait=" + strconv.FormatInt(maxYahooRateMaxWaitSeconds, 10)}, &config.YahooRateLimitFlags)
		got, err := yahooRateLimitFrom(v)
		require.NoError(t, err)
		assert.Equal(t, time.Duration(maxYahooRateMaxWaitSeconds)*time.Second, got.MaxWait)
	})
	for name, seconds := range map[string]int64{
		"max wait overflowing a Duration":          maxYahooRateMaxWaitSeconds + 1,
		"negative max wait overflowing a Duration": -maxYahooRateMaxWaitSeconds - 1,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			v := boundViper(t, []string{"--yahoo-rate-max-wait=" + strconv.FormatInt(seconds, 10)}, &config.YahooRateLimitFlags)
			_, err := yahooRateLimitFrom(v)
			require.ErrorIs(t, err, shared.ErrInvalidYahooRateLimit)
			assert.Contains(t, err.Error(), "--yahoo-rate-max-wait must be at most")
		})
	}
}

func TestYahooRateLimiterFrom(t *testing.T) {
	t.Parallel()
	redisClient := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { assert.NoError(t, redisClient.Close()) })

	t.Run("deployment scope by default", func(t *testing.T) {
		t.Parallel()
		limiter, err := yahooRateLimiterFrom(boundViper(t, nil, &config.YahooRateLimitFlags), redisClient, shared.YahooRateLimitKey)
		require.NoError(t, err)
		assert.IsType(t, &shared.DeploymentRateLimiter{}, limiter)
	})
	t.Run("process scope", func(t *testing.T) {
		t.Parallel()
		v := boundViper(t, []string{"--yahoo-rate-limit-scope=process"}, &config.YahooRateLimitFlags)
		limiter, err := yahooRateLimiterFrom(v, nil, shared.YahooRateLimitKey)
		require.NoError(t, err)
		assert.IsType(t, &shared.LocalRateLimiter{}, limiter)
	})
	t.Run("unknown scope", func(t *testing.T) {
		t.Parallel()
		v := boundViper(t, []string{"--yahoo-rate-limit-scope=cluster"}, &config.YahooRateLimitFlags)
		_, err := yahooRateLimiterFrom(v, redisClient, shared.YahooRateLimitKey)
		require.ErrorIs(t, err, errInvalidYahooRateLimitScope)
	})
	t.Run("deployment scope needs Redis", func(t *testing.T) {
		t.Parallel()
		_, err := yahooRateLimiterFrom(boundViper(t, nil, &config.YahooRateLimitFlags), nil, shared.YahooRateLimitKey)
		require.ErrorIs(t, err, shared.ErrInvalidYahooRateLimit)
	})
	t.Run("invalid rate", func(t *testing.T) {
		t.Parallel()
		v := boundViper(t, []string{"--yahoo-rate-limit=0"}, &config.YahooRateLimitFlags)
		_, err := yahooRateLimiterFrom(v, redisClient, shared.YahooRateLimitKey)
		require.ErrorIs(t, err, shared.ErrInvalidYahooRateLimit)
	})
	t.Run("overflowing max wait", func(t *testing.T) {
		t.Parallel()
		v := boundViper(t, []string{"--yahoo-rate-max-wait=" + strconv.FormatInt(maxYahooRateMaxWaitSeconds+1, 10)}, &config.YahooRateLimitFlags)
		_, err := yahooRateLimiterFrom(v, redisClient, shared.YahooRateLimitKey)
		require.ErrorIs(t, err, shared.ErrInvalidYahooRateLimit)
	})
}

// Not parallel: newYahooDraftRateLimiter reads the global viper.
func TestNewYahooDraftRateLimiter_UsesTheDraftBucket(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	viper.Set(config.FlagYahooRateLimitScope, config.YahooRateLimitScopeDeployment)
	viper.Set(config.FlagYahooRateLimit, config.DefaultYahooRateLimit)
	viper.Set(config.FlagYahooRateBurst, config.DefaultYahooRateBurst)
	viper.Set(config.FlagYahooRateMaxWait, config.DefaultYahooRateMaxWait)
	server := miniredis.RunT(t)
	redisClient := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { assert.NoError(t, redisClient.Close()) })
	limiter, err := newYahooDraftRateLimiter(redisClient)
	require.NoError(t, err)

	_, err = limiter.Reserve(context.Background())

	require.NoError(t, err)
	assert.True(t, server.Exists(shared.YahooDraftRateLimitKey), "live draft polls take their slots from the draft bucket")
	assert.False(t, server.Exists(shared.YahooRateLimitKey), "not from the workers' bucket")
}

func TestBoxscorePlayerCacheTTLFrom(t *testing.T) {
	t.Parallel()
	assert.Equal(t, time.Hour, boxscorePlayerCacheTTLFrom(boundViper(t, nil, &config.GobCacheFlags)))
	assert.Equal(t, 17*time.Minute, boxscorePlayerCacheTTLFrom(boundViper(t,
		[]string{"--boxscore-player-cache-ttl=17"}, &config.GobCacheFlags)))
}

func TestPlayerLandingMaxAgeFrom(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		args []string
		want time.Duration
	}{
		{"default", nil, 24 * time.Hour},
		{"override", []string{"--player-landing-max-age=6"}, 6 * time.Hour},
		{"zero disables refresh", []string{"--player-landing-max-age=0"}, 0},
		{"maximum", []string{"--player-landing-max-age=8760"}, 8760 * time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := playerLandingMaxAgeFrom(boundViper(t, tc.args, &config.PlayerLandingFlags))
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestPlayerLandingMaxAgeFromRejectsOutOfRange(t *testing.T) {
	t.Parallel()
	for _, hours := range []string{"-1", "8761"} {
		t.Run(hours, func(t *testing.T) {
			t.Parallel()
			_, err := playerLandingMaxAgeFrom(boundViper(t,
				[]string{"--player-landing-max-age=" + hours}, &config.PlayerLandingFlags))
			require.EqualError(t, err, "--player-landing-max-age: "+hours+" hours is outside [0, 8760]")
		})
	}
}

type stubCloser struct{ err error }

func (c stubCloser) Close() error { return c.err }

// closeOrWarn logs through zerolog's global logger, which this test
// replaces, so it must not run in parallel.
func TestCloseOrWarn(t *testing.T) {
	var buf bytes.Buffer
	previous := log.Logger
	log.Logger = zerolog.New(&buf)
	t.Cleanup(func() { log.Logger = previous })

	closeOrWarn(stubCloser{}, "redis client")
	assert.Empty(t, buf.String(), "a clean close logs nothing")

	closeOrWarn(stubCloser{err: errors.New("connection reset")}, "redis client")
	var entry map[string]string
	require.NoError(t, json.Unmarshal(buf.Bytes(), &entry))
	assert.Equal(t, map[string]string{
		"level":   "warn",
		"error":   "connection reset",
		"message": "failed to close redis client",
	}, entry)
}

func TestMauriceYahooLeaguesFrom(t *testing.T) {
	t.Parallel()
	ids, err := mauriceYahooLeaguesFrom(boundViper(t, nil, &config.MauriceFlags))
	require.NoError(t, err)
	assert.Empty(t, ids, "the default allows every league")
	ids, err = mauriceYahooLeaguesFrom(boundViper(t, []string{"--maurice-yahoo-leagues=29249, 1001"}, &config.MauriceFlags))
	require.NoError(t, err)
	assert.Equal(t, []int32{29249, 1001}, ids)
	_, err = mauriceYahooLeaguesFrom(boundViper(t, []string{"--maurice-yahoo-leagues=465.l.29249"}, &config.MauriceFlags))
	require.EqualError(t, err, `--maurice-yahoo-leagues: invalid Yahoo league ID "465.l.29249": want a positive number, e.g. 29249`)
}

func TestMauriceTimeZoneFrom(t *testing.T) {
	t.Parallel()
	loc, err := mauriceTimeZoneFrom(boundViper(t, nil, &config.MauriceFlags))
	require.NoError(t, err)
	assert.Equal(t, config.DefaultMauriceTimeZone, loc.String())
	assert.Equal(t, "America/New_York", loc.String(), "the default is most members' zone")
	loc, err = mauriceTimeZoneFrom(boundViper(t, []string{"--maurice-time-zone=America/Los_Angeles"}, &config.MauriceFlags))
	require.NoError(t, err)
	assert.Equal(t, "America/Los_Angeles", loc.String())
	_, err = mauriceTimeZoneFrom(boundViper(t, []string{"--maurice-time-zone=Local"}, &config.MauriceFlags))
	require.EqualError(t, err, `--maurice-time-zone: invalid time zone: "Local" is not an IANA time zone name`)
}

// The --maurice-max-tokens default is the Maurice service's own default, so
// the api and REPL never send a smaller budget than the service would.
func TestMauriceMaxTokensDefaultIsServiceDefault(t *testing.T) {
	t.Parallel()
	v := boundViper(t, nil, &config.MauriceFlags)
	assert.Equal(t, maurice.DefaultMaxTokens, v.GetInt(config.FlagMauriceMaxTokens))
}

func TestPlayerGameLogMaxAgeFrom(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		args []string
		want time.Duration
	}{
		{"default", nil, 24 * time.Hour},
		{"override", []string{"--player-game-log-max-age=6"}, 6 * time.Hour},
		{"zero disables refresh", []string{"--player-game-log-max-age=0"}, 0},
		{"maximum", []string{"--player-game-log-max-age=8760"}, 8760 * time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := playerGameLogMaxAgeFrom(boundViper(t, tc.args, &config.PlayerLogsFlags))
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestPlayerGameLogMaxAgeFromRejectsOutOfRange(t *testing.T) {
	t.Parallel()
	for _, hours := range []string{"-1", "8761"} {
		t.Run(hours, func(t *testing.T) {
			t.Parallel()
			_, err := playerGameLogMaxAgeFrom(boundViper(t,
				[]string{"--player-game-log-max-age=" + hours}, &config.PlayerLogsFlags))
			require.EqualError(t, err, "--player-game-log-max-age: "+hours+" hours is outside [0, 8760]")
		})
	}
}

func TestMauriceMembersAdminFrom(t *testing.T) {
	t.Parallel()
	groups := []*config.FlagGroup{&config.MauriceMembersAdminFlags, &config.AdminAuthFlags, &config.AppSessionFlags}
	assert.Equal(t, graph.MembersAdminAuth{Provider: appuser.ProviderAuthentik, Group: config.DefaultAdminGroup},
		mauriceMembersAdminFrom(boundViper(t, nil, groups...)), "off by default")
	v := boundViper(t, []string{"--maurice-members-admin-enabled", "--admin-group=ops", "--auth-provider=cloudflare"}, groups...)
	assert.Equal(t, graph.MembersAdminAuth{Enabled: true, Provider: appuser.ProviderCloudflare, Group: "ops"}, mauriceMembersAdminFrom(v))
}

func TestInviteConfigFrom(t *testing.T) {
	t.Parallel()
	groups := []*config.FlagGroup{&config.MauriceMembersAdminFlags, &config.SMTPFlags}
	got, err := inviteConfigFrom(boundViper(t, nil, groups...))
	require.NoError(t, err)
	assert.Equal(t, memberadmin.InviteConfig{
		SMTP: notify.SMTPConfig{Port: config.DefaultSMTPPort, Timeout: config.DefaultSMTPTimeout},
		URLs: map[string]string{},
	}, got, "no SMTP host and no invite URL by default")

	v := boundViper(t, []string{
		"--smtp-host=smtp.example.com", "--smtp-port=2525", "--smtp-username=u", "--smtp-password=p",
		"--smtp-from=maurice@example.com", "--invite-urls=maurice-crapettes=https://maurice.puckdb.ai",
	}, groups...)
	got, err = inviteConfigFrom(v)
	require.NoError(t, err)
	assert.Equal(t, memberadmin.InviteConfig{
		SMTP: notify.SMTPConfig{Host: "smtp.example.com", Port: 2525, Username: "u", Password: "p", Timeout: config.DefaultSMTPTimeout},
		From: "maurice@example.com",
		URLs: map[string]string{"maurice-crapettes": "https://maurice.puckdb.ai"},
	}, got)

	_, err = inviteConfigFrom(boundViper(t, []string{"--invite-urls=maurice.puckdb.ai"}, groups...))
	assert.EqualError(t, err, `--invite-urls: "maurice.puckdb.ai" is not instance=url`)
}

func TestAccessRecipesFrom(t *testing.T) {
	t.Parallel()
	got, err := accessRecipesFrom(boundViper(t, nil, &config.MauriceAccessFlags))
	require.NoError(t, err)
	assert.Equal(t, memberadmin.AccessRecipes{}, got, "no instance gated by default")

	got, err = accessRecipesFrom(boundViper(t, []string{"--maurice-access-recipes=maurice-crapettes=just cloudflared"}, &config.MauriceAccessFlags))
	require.NoError(t, err)
	assert.Equal(t, memberadmin.AccessRecipes{"maurice-crapettes": "just cloudflared"}, got)

	_, err = accessRecipesFrom(boundViper(t, []string{"--maurice-access-recipes=maurice-crapettes"}, &config.MauriceAccessFlags))
	assert.EqualError(t, err, `--maurice-access-recipes: "maurice-crapettes" is not instance=recipe`)
}
