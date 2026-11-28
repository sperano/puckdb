package matching

import (
	"cmp"
	"fmt"
	"slices"
	"testing"

	"github.com/sperano/nhl-api-go/nhl"
	"github.com/sperano/puckdb/internal/store"
	"github.com/stretchr/testify/assert"
)

// benchmarkPoolSize is the size of the production Yahoo ID pool the
// benchmarks match against.
const benchmarkPoolSize = 7148

// extraIndexNames are names the matcher cases lack: accents, HTML entities,
// case, padding and compound names on either side.
var extraIndexNames = [][2]string{
	{"Mathieu", "Dumas"},
	{"Émile", "Pélletier"},
	{"Emile", "Pelletier"},
	{"Sean", "O&#x27;Reilly"},
	{"Sean", "O'Reilly"},
	{"  MAX ", "comtois"},
	{"Jean Gabriel", "Pageau"},
	{"Jean", "Gabriel Pageau"},
	{"Jean.Gabriel", "Pageau"},
	{"J.G.", "Pageau"},
	{"Mike", "Green"},
	{"Michael", "Green"},
	{"Mick", "Green"},
	{"Max", "Guénette"},
	{"Zoë", "O-Reilly"},
}

// scanCandidates is step 1 as it ran before NameIndex: every pool entry
// normalized and compared for each NHL player. NameIndex must return
// exactly its candidates.
func scanCandidates(landing *nhl.PlayerLanding, pool map[store.YahooPlayerID]*store.YahooPlayer) []candidateMatch {
	nhlName := newPlayerName(landing.FirstName.Default, landing.LastName.Default)
	aliases := nicknameAliases[nhlName.first]
	var exact []candidateMatch
	for _, yahoo := range pool {
		yahooName := newPlayerName(yahoo.FirstName, yahoo.LastName)
		if yahooName.full() == nhlName.full() {
			splitDiffers := yahooName.first != nhlName.first || yahooName.last != nhlName.last
			exact = append(exact, candidateMatch{
				player:        yahoo,
				fuzzyMatched:  splitDiffers || yahooName.normalized || nhlName.normalized,
				fullNameMatch: splitDiffers,
			})
			continue
		}
		if yahooName.last == nhlName.last && slices.Contains(aliases, yahooName.first) {
			exact = append(exact, candidateMatch{player: yahoo, fuzzyMatched: true})
		}
	}
	if len(exact) > 0 {
		return exact
	}
	nhlLoose := newLooseName(nhlName)
	var loose []candidateMatch
	for _, yahoo := range pool {
		yahooLoose := newLooseName(newPlayerName(yahoo.FirstName, yahoo.LastName))
		if slices.Equal(yahooLoose.full(), nhlLoose.full()) {
			loose = append(loose, candidateMatch{
				player:        yahoo,
				fuzzyMatched:  true,
				fullNameMatch: !slices.Equal(yahooLoose.first, nhlLoose.first),
			})
			continue
		}
		if slices.Equal(yahooLoose.last, nhlLoose.last) && looseFirstNamesMatch(nhlLoose.first, yahooLoose.first) {
			loose = append(loose, candidateMatch{player: yahoo, fuzzyMatched: true})
		}
	}
	return loose
}

// indexTestPool returns every Yahoo name of the matcher cases and
// extraIndexNames, renumbered so that no two entries share an ID.
func indexTestPool() map[store.YahooPlayerID]*store.YahooPlayer {
	var names [][2]string
	for _, cases := range [][]matchCase{nameCases, looseNameCases, jerseyCases, birthDateCases, teamCases, ambiguousCases} {
		for _, c := range cases {
			for _, p := range c.pool {
				names = append(names, [2]string{p.FirstName, p.LastName})
			}
		}
	}
	names = append(names, extraIndexNames...)
	pool := make(map[store.YahooPlayerID]*store.YahooPlayer, len(names))
	for i, n := range names {
		id := store.YahooPlayerID(i + 1)
		pool[id] = &store.YahooPlayer{YahooID: id, FirstName: n[0], LastName: n[1]}
	}
	return pool
}

// indexTestQueries returns the NHL names of the matcher cases, every pool
// name and extraIndexNames.
func indexTestQueries(pool map[store.YahooPlayerID]*store.YahooPlayer) [][2]string {
	var queries [][2]string
	for _, cases := range [][]matchCase{nameCases, looseNameCases, jerseyCases, birthDateCases, teamCases, ambiguousCases} {
		for _, c := range cases {
			queries = append(queries, [2]string{c.first, c.last})
		}
	}
	for _, p := range pool {
		queries = append(queries, [2]string{p.FirstName, p.LastName})
	}
	return append(queries, [2]string{"Nobody", "Atall"}, [2]string{"P.O", "Joseph"})
}

// candidateKey is a candidate as the matcher reads it.
type candidateKey struct {
	id            store.YahooPlayerID
	fuzzy, full   bool
	first, last   string
	samePlayerPtr bool
}

func candidateKeys(matches []candidateMatch, pool map[store.YahooPlayerID]*store.YahooPlayer) []candidateKey {
	keys := make([]candidateKey, 0, len(matches))
	for _, m := range matches {
		keys = append(keys, candidateKey{
			id: m.player.YahooID, fuzzy: m.fuzzyMatched, full: m.fullNameMatch,
			first: m.player.FirstName, last: m.player.LastName,
			samePlayerPtr: pool[m.player.YahooID] == m.player,
		})
	}
	slices.SortFunc(keys, func(a, b candidateKey) int { return cmp.Compare(a.id, b.id) })
	return keys
}

// TestNameIndexMatchesThePoolScan checks that the index returns, for every
// name of the matcher cases against all of their Yahoo names at once, the
// candidates (with the same fuzzy and full-name flags, and the pool's own
// entries) the full pool scan returned.
func TestNameIndexMatchesThePoolScan(t *testing.T) {
	t.Parallel()
	pool := indexTestPool()
	index := NewNameIndex(pool)
	for _, q := range indexTestQueries(pool) {
		landing := matchCase{first: q[0], last: q[1]}.landing()
		want := candidateKeys(scanCandidates(landing, pool), pool)
		got := candidateKeys(index.Candidates(landing).matches, pool)
		assert.Equal(t, want, got, "%q %q", q[0], q[1])
	}
}

// TestNameIndexListsCandidatesByYahooID checks the stable order: the
// candidates of one bucket come by Yahoo ID, whatever the map order.
func TestNameIndexListsCandidatesByYahooID(t *testing.T) {
	t.Parallel()
	pool := map[store.YahooPlayerID]*store.YahooPlayer{}
	for _, id := range []store.YahooPlayerID{30, 10, 20} {
		pool[id] = &store.YahooPlayer{YahooID: id, FirstName: "John", LastName: "Smith"}
	}
	matches := NewNameIndex(pool).Candidates(matchCase{first: "John", last: "Smith"}.landing()).matches
	var ids []store.YahooPlayerID
	for _, m := range matches {
		ids = append(ids, m.player.YahooID)
	}
	assert.Equal(t, []store.YahooPlayerID{10, 20, 30}, ids)
}

// A birth date set on a pool entry after the index is built is seen by the
// match, as addYahooBirthDates relies on.
func TestCandidatesSeeBirthDatesSetAfterIndexing(t *testing.T) {
	t.Parallel()
	c := matchCase{first: "Bryan", last: "Hextall", birth: hextallJrBirth}
	pool := map[store.YahooPlayerID]*store.YahooPlayer{
		22424: {YahooID: 22424, FirstName: "Bryan", LastName: "Hextall"},
		22425: {YahooID: 22425, FirstName: "Bryan", LastName: "Hextall"},
	}
	candidates := NewNameIndex(pool).Candidates(c.landing())
	assert.Equal(t, []store.YahooPlayerID{22424, 22425}, candidates.BirthDatesNeeded(c.landing(), c.birth))

	pool[22424].BirthDate = hextallSrBirth
	pool[22425].BirthDate = hextallJrBirth
	result, err := candidates.Match(c.landing(), "", c.birth, nil)
	assert.NoError(t, err)
	assert.Equal(t, YahooIDMatchResult{YahooID: 22425, Matched: true, Reason: MatchReasonNameBirthdate}, result)
	assert.Nil(t, candidates.BirthDatesNeeded(c.landing(), c.birth))
}

func TestNormalizeName(t *testing.T) {
	t.Parallel()
	cases := []struct{ in, want string }{
		{"Connor", "connor"},
		{"  McDAVID ", "mcdavid"},
		{"O'Reilly", "o'reilly"},
		{"Jean-Gabriel", "jean-gabriel"},
		{"O&#x27;Reilly", "o'reilly"},
		{"Tom &amp; Jerry", "tom & jerry"},
		{"Émile", "emile"},
		{"Zoë Guénette", "zoe guenette"},
		{"", ""},
	}
	for _, tc := range cases {
		assert.Equal(t, tc.want, NormalizeName(tc.in), "%q", tc.in)
	}
}

func TestIsPlainASCII(t *testing.T) {
	t.Parallel()
	assert.True(t, isPlainASCII("P.O Joseph-O'Reilly"))
	assert.True(t, isPlainASCII(""))
	assert.False(t, isPlainASCII("O&#x27;Reilly"))
	assert.False(t, isPlainASCII("Émile"))
}

// benchmarkPool is a pool of benchmarkPoolSize distinct ASCII names.
func benchmarkPool() map[store.YahooPlayerID]*store.YahooPlayer {
	pool := make(map[store.YahooPlayerID]*store.YahooPlayer, benchmarkPoolSize)
	for i := range benchmarkPoolSize {
		id := store.YahooPlayerID(i + 1)
		pool[id] = &store.YahooPlayer{YahooID: id, FirstName: fmt.Sprintf("First%d", i), LastName: fmt.Sprintf("Last%d", i)}
	}
	return pool
}

func BenchmarkNameIndexCandidates(b *testing.B) {
	index := NewNameIndex(benchmarkPool())
	exact := matchCase{first: "First42", last: "Last42"}.landing()
	missing := matchCase{first: "Nobody", last: "Atall"}.landing()
	for b.Loop() {
		index.Candidates(exact)
		index.Candidates(missing)
	}
}

func BenchmarkNewNameIndex(b *testing.B) {
	pool := benchmarkPool()
	for b.Loop() {
		NewNameIndex(pool)
	}
}

func BenchmarkScanCandidates(b *testing.B) {
	pool := benchmarkPool()
	exact := matchCase{first: "First42", last: "Last42"}.landing()
	missing := matchCase{first: "Nobody", last: "Atall"}.landing()
	for b.Loop() {
		scanCandidates(exact, pool)
		scanCandidates(missing, pool)
	}
}
