package appuser

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sperano/puckdb/internal/fixtures/pgtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func openMemberStores(t *testing.T) (*PGStore, *PGStore, *pgxpool.Pool) {
	t.Helper()
	pool := pgtest.Open(t, "app_members")
	return newStore(t, pool, testInstance), newStore(t, pool, otherInstance), pool
}

func parsed(t *testing.T, yaml string) Members {
	t.Helper()
	members, err := ParseMembers([]byte(yaml))
	require.NoError(t, err)
	return members
}

func statuses(imported []ImportedMember) map[string]ImportStatus {
	got := map[string]ImportStatus{}
	for _, m := range imported {
		got[m.Email] = m.Status
	}
	return got
}

func TestPGStore_ImportMembersThenReadThem(t *testing.T) {
	store, other, _ := openMemberStores(t)
	ctx := context.Background()
	file := parsed(t, `
Eric@Example.com: {name: Éric, send_invite: true}
jean@example.com: {yahoo_email: Jean.T@yahoo.ca}
zoe@example.com:
`)
	imported, err := store.ImportMembers(ctx, file)
	require.NoError(t, err)
	assert.Equal(t, map[string]ImportStatus{
		"eric@example.com": ImportAdded, "jean@example.com": ImportAdded, "zoe@example.com": ImportAdded,
	}, statuses(imported))

	members, err := store.Members(ctx)
	require.NoError(t, err)
	assert.Equal(t, []MemberEntry{
		{Email: "eric@example.com", Member: Member{Name: "Éric", YahooEmail: "eric@example.com", Invite: true}},
		{Email: "jean@example.com", Member: Member{YahooEmail: "Jean.T@yahoo.ca"}},
		{Email: "zoe@example.com", Member: Member{YahooEmail: "zoe@example.com"}},
	}, members.Entries(), "an entry without a Yahoo email gets its login email; its own is kept")

	none, err := other.Members(ctx)
	require.NoError(t, err)
	assert.Zero(t, none.Len(), "members belong to one instance")

	imported, err = store.ImportMembers(ctx, file)
	require.NoError(t, err)
	assert.Equal(t, map[string]ImportStatus{
		"eric@example.com": ImportUnchanged, "jean@example.com": ImportUnchanged, "zoe@example.com": ImportUnchanged,
	}, statuses(imported), "importing the same file again changes nothing")
}

func TestPGStore_ImportMembersUpdatesAndKeepsOthers(t *testing.T) {
	store, _, _ := openMemberStores(t)
	ctx := context.Background()
	_, err := store.ImportMembers(ctx, parsed(t, "eric@example.com: {name: Éric, send_invite: true}\njean@example.com: {name: Jean}\n"))
	require.NoError(t, err)

	imported, err := store.ImportMembers(ctx, parsed(t, "ERIC@example.com: {yahoo_email: eric@yahoo.ca}\n"))
	require.NoError(t, err)
	assert.Equal(t, map[string]ImportStatus{"eric@example.com": ImportUpdated}, statuses(imported))

	members, err := store.Members(ctx)
	require.NoError(t, err)
	assert.Equal(t, []MemberEntry{
		{Email: "eric@example.com", Member: Member{YahooEmail: "eric@yahoo.ca"}},
		{Email: "jean@example.com", Member: Member{Name: "Jean", YahooEmail: "jean@example.com"}},
	}, members.Entries(), "the file's values replace the stored ones; a member the file leaves out stays")
}

// An entry stating active stores it; one without the key adds an inactive
// member and leaves a stored member's value as it is.
func TestPGStore_ImportMembersActive(t *testing.T) {
	store, _, _ := openMemberStores(t)
	ctx := context.Background()
	imported, err := store.ImportMembers(ctx, parsed(t, `
eric@example.com: {name: Éric, active: true}
jean@example.com: {name: Jean}
zoe@example.com: {active: false}
`))
	require.NoError(t, err)
	given := map[string]bool{}
	for _, m := range imported {
		given[m.Email] = m.ActiveGiven
	}
	assert.Equal(t, map[string]bool{"eric@example.com": true, "jean@example.com": false, "zoe@example.com": true}, given)
	members, err := store.Members(ctx)
	require.NoError(t, err)
	assert.Equal(t, []MemberEntry{
		{Email: "eric@example.com", Member: Member{Name: "Éric", YahooEmail: "eric@example.com", Active: true}},
		{Email: "jean@example.com", Member: Member{Name: "Jean", YahooEmail: "jean@example.com"}},
		{Email: "zoe@example.com", Member: Member{YahooEmail: "zoe@example.com"}},
	}, members.Entries(), "a new member without active is inactive")

	imported, err = store.ImportMembers(ctx, parsed(t, "eric@example.com: {name: Éric}\nzoe@example.com: {active: true}\n"))
	require.NoError(t, err)
	assert.Equal(t, map[string]ImportStatus{"eric@example.com": ImportUnchanged, "zoe@example.com": ImportUpdated},
		statuses(imported), "an unstated active is no change")
	members, err = store.Members(ctx)
	require.NoError(t, err)
	eric, _ := members.Lookup("eric@example.com")
	assert.True(t, eric.Active, "kept when the file does not state it")
	zoe, _ := members.Lookup("zoe@example.com")
	assert.True(t, zoe.Active, "set when the file states it")

	imported, err = store.ImportMembers(ctx, parsed(t, "eric@example.com: {name: Éric, active: false}\n"))
	require.NoError(t, err)
	assert.Equal(t, map[string]ImportStatus{"eric@example.com": ImportUpdated}, statuses(imported))
	members, err = store.Members(ctx)
	require.NoError(t, err)
	eric, _ = members.Lookup("eric@example.com")
	assert.False(t, eric.Active, "an explicit false makes a stored member inactive")
}

func TestPGStore_ImportMembersFillsAStoredNullYahooEmailOnce(t *testing.T) {
	store, _, pool := openMemberStores(t)
	ctx := context.Background()
	_, err := pool.Exec(ctx, `INSERT INTO app_members (instance, email, name) VALUES ($1, 'eric@example.com', 'Éric')`, testInstance)
	require.NoError(t, err)
	file := parsed(t, "Eric@Example.com: {name: Éric}\n")

	imported, err := store.ImportMembers(ctx, file)
	require.NoError(t, err)
	assert.Equal(t, map[string]ImportStatus{"eric@example.com": ImportUpdated}, statuses(imported))
	assert.Equal(t, "eric@example.com", imported[0].YahooEmail, "the result shows the stored value")

	imported, err = store.ImportMembers(ctx, file)
	require.NoError(t, err)
	assert.Equal(t, map[string]ImportStatus{"eric@example.com": ImportUnchanged}, statuses(imported))
}

func TestPGStore_MembersLeavesOutAnInvalidStoredMember(t *testing.T) {
	store, _, pool := openMemberStores(t)
	ctx := context.Background()
	_, err := pool.Exec(ctx, `INSERT INTO app_members (instance, email, yahoo_email) VALUES ($1, 'eric@example.com', 'eric'), ($1, 'jean@example.com', 'jean@yahoo.ca')`, testInstance)
	require.NoError(t, err)
	members, err := store.Members(ctx)
	require.NoError(t, err)
	assert.Equal(t, []MemberEntry{{Email: "jean@example.com", Member: Member{YahooEmail: "jean@yahoo.ca"}}}, members.Entries(),
		"a row refused by the member checks is left out; the instance's other members are still read")
}

func TestPGStore_ImportMembersIsAtomic(t *testing.T) {
	store, _, pool := openMemberStores(t)
	ctx := context.Background()
	_, err := pool.Exec(ctx, `
CREATE FUNCTION refuse_zoe_member() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
	IF NEW.email = 'zoe@example.com' THEN RAISE EXCEPTION 'zoe refused'; END IF;
	RETURN NEW;
END $$;
CREATE TRIGGER refuse_zoe_member BEFORE INSERT ON app_members FOR EACH ROW EXECUTE FUNCTION refuse_zoe_member();`)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := pool.Exec(context.Background(), `DROP TRIGGER refuse_zoe_member ON app_members; DROP FUNCTION refuse_zoe_member();`)
		require.NoError(t, err)
	})

	_, err = store.ImportMembers(ctx, parsed(t, "eric@example.com: {name: Éric}\njean@example.com:\nzoe@example.com:\n"))
	require.ErrorContains(t, err, "import member zoe@example.com: ")
	require.ErrorContains(t, err, "zoe refused")

	var stored int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM app_members`).Scan(&stored))
	assert.Zero(t, stored, "a member failing after others leaves none of them imported")
}
