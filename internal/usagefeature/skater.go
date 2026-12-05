package usagefeature

import (
	"cmp"
	"slices"

	"github.com/sperano/puckdb/internal/playerfeature"
)

const secondsPerMinute = 60

func (s *season) skaterUsage() []SkaterUsage {
	var out []SkaterUsage
	for _, rows := range byPlayer(s.skaters, func(r SkaterGame) int64 { return r.PlayerID }) {
		for _, w := range playerfeature.Windows() {
			out = append(out, s.skaterWindow(w, windowTail(rows, w)))
		}
	}
	return out
}

// skaterTallies accumulates a skater's window, one tally per input.
type skaterTallies struct {
	toi, even, powerPlay, shortHanded, ppShare, shShare tally
	shots, attempts, ppp                                tally
}

func (s *season) skaterWindow(w playerfeature.Window, rows []SkaterGame) SkaterUsage {
	var t skaterTallies
	var covered []SkaterGame // games with a shift-chart line for the skater
	for _, r := range rows {
		toi := float64(r.TOISeconds)
		t.toi.add(toi, 1)
		t.shots.add(float64(r.ShotsOnGoal), toi)
		game := s.games[s.order[r.GameID]]
		if strength, ok := s.strength[gamePlayer{r.GameID, r.PlayerID}]; game.ShiftChart && ok {
			club := s.clubStrength[gamePlayer{r.GameID, r.TeamID}]
			t.even.add(float64(strength.Even), 1)
			t.powerPlay.add(float64(strength.PowerPlay), 1)
			t.shortHanded.add(float64(strength.ShortHanded), 1)
			t.ppShare.add(float64(strength.PowerPlay), float64(club.PowerPlay))
			t.shShare.add(float64(strength.ShortHanded), float64(club.ShortHanded))
			covered = append(covered, r)
		}
		if game.PlayByPlay {
			t.attempts.add(float64(s.attempts[gamePlayer{r.GameID, r.PlayerID}]), toi)
		}
		if game.Logs == LogsImported {
			t.ppp.add(float64(r.PowerPlayPoints), 1)
		}
	}
	n := len(rows)
	last := rows[n-1]
	return SkaterUsage{
		PlayerID: last.PlayerID,
		Span: playerfeature.Span{
			Window: w, TeamID: last.TeamID, GamesPlayed: n,
			FirstGameDate: s.games[s.order[rows[0].GameID]].Date, LastGameDate: s.games[s.order[last.GameID]].Date,
		},
		TOIPerGame:             t.toi.metric(n, 1.0/secondsPerMinute),
		EvenTOIPerGame:         t.even.metric(n, 1.0/secondsPerMinute),
		PowerPlayTOIPerGame:    t.powerPlay.metric(n, 1.0/secondsPerMinute),
		ShortHandedTOIPerGame:  t.shortHanded.metric(n, 1.0/secondsPerMinute),
		PowerPlayShare:         t.ppShare.metric(n, 1),
		ShortHandedShare:       t.shShare.metric(n, 1),
		ShotsPer60:             t.shots.metric(n, secondsPerHour),
		ShotAttemptsPer60:      t.attempts.metric(n, secondsPerHour),
		PowerPlayPointsPerGame: t.ppp.metric(n, 1),
		Linemates:              s.linemates(covered, int(t.even.num), n),
	}
}

// linemates ranks the teammates of the covered games by shared
// even-strength time, as a share of the skater's evenSeconds.
func (s *season) linemates(covered []SkaterGame, evenSeconds, games int) Linemates {
	l := Linemates{Status: coverageStatus(len(covered), games), CoveredGames: len(covered), Games: games}
	if l.Status.Readable() && evenSeconds == 0 {
		l.Status = StatusNotApplicable
	}
	if !l.Status.Readable() {
		return l
	}
	byTeammate := map[int64]*Linemate{}
	for _, r := range covered {
		for _, p := range s.pairs[gamePlayer{r.GameID, r.PlayerID}] {
			m := byTeammate[p.TeammateID]
			if m == nil {
				m = &Linemate{TeammateID: p.TeammateID}
				byTeammate[p.TeammateID] = m
			}
			m.SharedSeconds += p.SharedSeconds
			m.GamesTogether++
		}
	}
	top := make([]Linemate, 0, len(byTeammate))
	for _, m := range byTeammate {
		m.Share = float64(m.SharedSeconds) / float64(evenSeconds)
		top = append(top, *m)
	}
	slices.SortFunc(top, func(a, b Linemate) int {
		return cmp.Or(cmp.Compare(b.SharedSeconds, a.SharedSeconds), cmp.Compare(a.TeammateID, b.TeammateID))
	})
	l.Top = top[:min(len(top), TopLinemates)]
	return l
}
