package matching

import (
	"cmp"
	"slices"
	"strings"

	"github.com/sperano/nhl-api-go/nhl"
	"github.com/sperano/puckdb/internal/store"
)

// looseKeySeparator joins loose words into a map key. looseWords splits at
// whitespace, so no word holds it and two word lists share a key only when
// they are equal.
const looseKeySeparator = " "

// NameIndex is a Yahoo ID pool indexed by normalized name, built once so
// that each NHL player's name candidates (step 1 of MatchYahooID) cost a few
// map lookups instead of normalizing and comparing every pool entry. It
// holds the pool's entries, not copies: a birth date set on an entry after
// the index is built is seen by the candidates. Names must not change once
// it is built. Safe for concurrent reads.
type NameIndex struct {
	byFull      map[string][]indexedPlayer // playerName.full()
	byLast      map[string][]indexedPlayer // playerName.last, for nickname aliases
	byLooseFull map[string][]indexedPlayer // looseName.full() words
	byLooseLast map[string][]indexedPlayer // looseName.last words, for aliases and initials
}

// indexedPlayer is a pool entry with its names normalized once.
type indexedPlayer struct {
	player *store.YahooPlayer
	name   playerName
	loose  looseName
}

// NewNameIndex indexes pool's entries by name. Each bucket lists its
// entries by Yahoo ID, so candidates come in a stable order.
func NewNameIndex(pool map[store.YahooPlayerID]*store.YahooPlayer) *NameIndex {
	entries := make([]indexedPlayer, 0, len(pool))
	for _, p := range pool {
		name := newPlayerName(p.FirstName, p.LastName)
		entries = append(entries, indexedPlayer{player: p, name: name, loose: newLooseName(name)})
	}
	slices.SortFunc(entries, func(a, b indexedPlayer) int { return cmp.Compare(a.player.YahooID, b.player.YahooID) })

	ix := &NameIndex{
		byFull:      make(map[string][]indexedPlayer, len(entries)),
		byLast:      make(map[string][]indexedPlayer, len(entries)),
		byLooseFull: make(map[string][]indexedPlayer, len(entries)),
		byLooseLast: make(map[string][]indexedPlayer, len(entries)),
	}
	for _, e := range entries {
		ix.byFull[e.name.full()] = append(ix.byFull[e.name.full()], e)
		ix.byLast[e.name.last] = append(ix.byLast[e.name.last], e)
		ix.byLooseFull[looseKey(e.loose.full())] = append(ix.byLooseFull[looseKey(e.loose.full())], e)
		ix.byLooseLast[looseKey(e.loose.last)] = append(ix.byLooseLast[looseKey(e.loose.last)], e)
	}
	return ix
}

// looseKey is the map key of a list of loose words.
func looseKey(words []string) string { return strings.Join(words, looseKeySeparator) }

// Candidates is step 1 of MatchYahooID for one NHL player: the pool entries
// whose name matches the landing's. Compute it once per player and pass it
// to both BirthDatesNeeded and Match.
type Candidates struct {
	matches []candidateMatch
}

// Candidates returns the name candidates of landing: the entries whose
// normalized full name equals the NHL player's, or whose first name is a
// nickname alias of the NHL first name with the same last name; only when
// there are none, the loose comparison (hyphens, dots and spaces read
// alike, aliases and initials for a first name).
func (ix *NameIndex) Candidates(landing *nhl.PlayerLanding) Candidates {
	nhlName := newPlayerName(landing.FirstName.Default, landing.LastName.Default)
	if matches := ix.exactCandidates(nhlName); len(matches) > 0 {
		return Candidates{matches: matches}
	}
	return Candidates{matches: ix.looseCandidates(nhlName)}
}

// exactCandidates returns the strict matches from the index: the full name
// matches, then the same-last-name entries whose first name is a nickname
// alias. An entry with the same full name is never also an alias match.
func (ix *NameIndex) exactCandidates(nhlName playerName) []candidateMatch {
	var matches []candidateMatch
	for _, e := range ix.byFull[nhlName.full()] {
		splitDiffers := e.name.first != nhlName.first || e.name.last != nhlName.last
		matches = append(matches, candidateMatch{
			player:        e.player,
			fuzzyMatched:  splitDiffers || e.name.normalized || nhlName.normalized,
			fullNameMatch: splitDiffers,
		})
	}
	aliases := nicknameAliases[nhlName.first]
	if len(aliases) == 0 {
		return matches
	}
	for _, e := range ix.byLast[nhlName.last] {
		if e.name.full() != nhlName.full() && slices.Contains(aliases, e.name.first) {
			matches = append(matches, candidateMatch{player: e.player, fuzzyMatched: true})
		}
	}
	return matches
}

// looseCandidates is the loose comparison over the index: the same loose
// full name, then the same loose last name with a first name that is an
// alias or the initials of the other. Every such match is fuzzy.
func (ix *NameIndex) looseCandidates(nhlName playerName) []candidateMatch {
	nhlLoose := newLooseName(nhlName)
	fullKey := looseKey(nhlLoose.full())
	var matches []candidateMatch
	for _, e := range ix.byLooseFull[fullKey] {
		matches = append(matches, candidateMatch{
			player:        e.player,
			fuzzyMatched:  true,
			fullNameMatch: !slices.Equal(e.loose.first, nhlLoose.first),
		})
	}
	for _, e := range ix.byLooseLast[looseKey(nhlLoose.last)] {
		if looseKey(e.loose.full()) != fullKey && looseFirstNamesMatch(nhlLoose.first, e.loose.first) {
			matches = append(matches, candidateMatch{player: e.player, fuzzyMatched: true})
		}
	}
	return matches
}
