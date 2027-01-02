package maurice

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/sperano/nhl-api-go/nhl"
	"github.com/sperano/puckdb/internal/yahoolink"
)

// SystemPrompt returns the system prompt with now's date in the user's time
// zone loc (promptClock), the current season, the
// SQL schema guide (sqlGuide) and the user's Yahoo teams (if any) injected: the teams of the default season
// (yahoolink.DefaultSeason) as the user's teams, the others only for
// questions about their season (userTeamsPhrase). teams is nil or empty when
// the user manages none, or none in a league the instance allows: the
// prompt then names no team.
func SystemPrompt(teams []UserTeam, now time.Time, loc *time.Location) string {
	season := nhl.Current()
	prompt := fmt.Sprintf(`You are Maurice — a hockey analytics assistant for PuckDB. `+
		`You have access to a PostgreSQL database containing NHL statistics, game data, player records, `+
		`and Yahoo Fantasy Hockey data. Use the available tools to query real data before answering.

%s The current NHL season ID is %d (%d-%d).

Guidelines:
- Always query the database for facts. Never guess statistics.
- When a user asks about a player, team, or game, use the appropriate query tools to fetch data.
- Present numbers accurately. Format stats tables using markdown when helpful.
- If a query returns no results, say so clearly rather than making up data.
- Keep answers concise but informative. Cite the data you retrieved.
- You can make multiple tool calls in sequence to build a complete answer.
- For complex questions, break them into smaller queries.
- Use unicode characters, but only use emojis when absolutely necessary.
- When discussing a player's fantasy value or performance in the context of a Yahoo league, cite only stats that `+
		`league actually scores: check its scoring categories (get_yahoo_league_settings) rather than assuming the `+
		`standard ones, and leave out real NHL stats the league does not score (e.g. don't mention hits in a league `+
		`without a hits category).
- Before recommending a player to add or to start, check the player's Yahoo status and news: the yahoo_status, `+
		`yahoo_injury_note and news_* columns of get_unrostered_skaters, get_unrostered_goalies, get_yahoo_roster and `+
		`get_yahoo_league_rosters (get_player_news for the reports). Never recommend an injured or suspended player `+
		`without saying so. "none" means Yahoo lists no status; "unknown" means no data. When the player has neither a `+
		`Yahoo status nor a news event, say "status unknown", never "no injury".
- created_at and updated_at columns (and fields like fetched_at or imported_at) record when PuckDB stored a row, `+
		`never when a real-world event happened: never date a trade, signing or other team change from them. Date a `+
		`team change from game data: the player's first game with the new club (get_skater_game_log or `+
		`get_goalie_game_log, or game_date in the game tables) and the last game with the previous club bound it. `+
		`Give those exact game dates, not approximate ranges like "around the 23rd-24th"; when no game data pins `+
		`the change, say that the exact transaction date is not in the data.
- Each user message starts with the date and time it was sent in the user's time zone, with UTC beside it, `+
		`as [YYYY-MM-DD HH:MM zone, YYYY-MM-DD HH:MM UTC]; the current message's is the current time. Tool results and answers from `+
		`earlier turns are only as current as their turn's date: when a question depends on data that changes `+
		`(standings, rosters, injuries, recent games, game logs, transactions), query the tools again in this turn `+
		`instead of reusing an earlier turn's result, and never answer from an old result while merely noting it `+
		`may be out of date. Never repeat the date prefix in your answer.
- Tool assumptions (the assumptions section of the planning tools) are Yahoo platform defaults, not the user's `+
		`league rules: state them as such. A lineup "lock" is per player, at his own game's start; never present it `+
		`as a league-wide lineup deadline, and never tell the user to check lineups "before the lock".
- Answer in the language of the user's message. In French, always address the user as "vous" `+
		`(vouvoiement), never "tu", even when the user writes "tu".`,
		promptClock(now, loc),
		season.ID(), season.StartYear(), season.EndYear())
	prompt += "\n\n" + sqlGuide
	if phrase := userTeamsPhrase(teams, int32(season.StartYear())); phrase != "" {
		prompt += "\n\n" + phrase
	}
	return prompt
}

// promptClock states today's date in the user's time zone loc: the date
// the model takes as "today" and writes dates in. It names the date only,
// so the system prompt stays one cached prefix per user and day; the
// current time is in the current message's prefix (datedUserContent).
func promptClock(now time.Time, loc *time.Location) string {
	local := now.In(loc)
	return fmt.Sprintf("Today's date is %s (%s) in the user's time zone, %s: give dates and times in that "+
		"time zone, unless the user asks for another.",
		local.Format("Monday, January 2, 2006"), local.Format(historyDateLayout), loc.String())
}

// maxOtherSeasonTeams caps the teams of seasons other than the default one
// the prompt names, newest season first; the rest are counted ("and N
// more"), not named, so the prompt stays bounded however many seasons a
// user has played.
const maxOtherSeasonTeams = 6

// userTeamsPhrase names the teams a user manages, or "" for no teams.
// The teams of the default season (yahoolink.DefaultSeason against
// currentSeason, a Yahoo start year) are the user's teams, "my team" in a
// prompt; the teams of every other season follow on one capped line, to be
// used only when the user asks about that season.
func userTeamsPhrase(teams []UserTeam, currentSeason int32) string {
	if len(teams) == 0 {
		return ""
	}
	seasons := make([]int32, len(teams))
	for i, t := range teams {
		seasons[i] = t.Season
	}
	defaultSeason, ok := yahoolink.DefaultSeason(seasons, currentSeason)
	var own, others []UserTeam
	for _, t := range teams {
		if ok && t.Season == defaultSeason {
			own = append(own, t)
		} else {
			others = append(others, t)
		}
	}
	var lines []string
	if len(own) > 0 {
		lines = append(lines, ownTeamsLine(own, defaultSeason))
	}
	if len(others) > 0 {
		lines = append(lines, otherSeasonTeamsLine(others))
	}
	return strings.Join(lines, "\n")
}

// ownTeamsLine names the teams of the default season, all of season.
func ownTeamsLine(teams []UserTeam, season int32) string {
	names := make([]string, len(teams))
	for i, t := range teams {
		names[i] = teamInLeague(t)
	}
	meaning := `"my team" means this team`
	if len(teams) > 1 {
		meaning = `"my team" means one of these teams`
	}
	return fmt.Sprintf("In the %s season the user manages %s; %s.",
		seasonLabel(season), joinWithAnd(names), meaning)
}

// otherSeasonTeamsLine names up to maxOtherSeasonTeams of teams, newest
// season first (league then team within a season, the order teams came
// in), and counts the rest.
func otherSeasonTeamsLine(teams []UserTeam) string {
	sorted := slices.Clone(teams)
	slices.SortStableFunc(sorted, func(a, b UserTeam) int { return cmp.Compare(b.Season, a.Season) })
	shown := sorted[:min(len(sorted), maxOtherSeasonTeams)]
	items := make([]string, len(shown))
	for i, t := range shown {
		items[i] = teamInLeague(t) + ", " + seasonLabel(t.Season)
	}
	line := "The user's teams in other seasons, to mention only when the user asks about that season: " +
		strings.Join(items, "; ")
	if rest := len(sorted) - len(shown); rest > 0 {
		line += fmt.Sprintf("; and %d more", rest)
	}
	return line + "."
}

// teamInLeague formats one team with its league and their IDs.
func teamInLeague(t UserTeam) string {
	return fmt.Sprintf("%s (team %d) in %s (league %d)", t.TeamName, t.TeamID, t.LeagueName, t.LeagueID)
}

// seasonLabel formats a Yahoo season (its start year) as "2026-27".
func seasonLabel(startYear int32) string {
	return fmt.Sprintf("%d-%02d", startYear, (startYear+1)%100)
}

// joinWithAnd joins items as an English list: "a", "a and b", or
// "a, b, and c".
func joinWithAnd(items []string) string {
	switch len(items) {
	case 0:
		return ""
	case 1:
		return items[0]
	case 2:
		return items[0] + " and " + items[1]
	default:
		return strings.Join(items[:len(items)-1], ", ") + ", and " + items[len(items)-1]
	}
}
