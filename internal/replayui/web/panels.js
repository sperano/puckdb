"use strict";
// The replay page's recap and fantasy-team panels. app.js owns the state
// and calls create(ctx) once; render(limit, players) draws the recap,
// fantasy and data panels up to the horizon (ReplayRecap), so none ever
// shows past what a spoiler-free viewer has watched. The fantasy panel loads the caller's teams of the
// game's season and one team's night (GraphQL replayFantasyTeams /
// replayFantasyNight), which carry no statistics: a player's line is
// counted here from the timeline's events.

(function (root) {
  const FANTASY_TEAMS_QUERY = `query FantasyTeams($gameId: Int64!) {
  replayFantasyTeams(gameId: $gameId) { leagueId leagueName teamId teamName season }
}`;
  const FANTASY_NIGHT_QUERY = `query FantasyNight($gameId: Int64!, $leagueId: Int!, $teamId: Int!) {
  replayFantasyNight(gameId: $gameId, leagueId: $leagueId, teamId: $teamId) {
    team { leagueId leagueName teamId teamName season } date roster
    players { yahooPlayerId nhlPlayerId name selectedPosition status teamId otherGameId }
  }
}`;
  const IN_GAME = "in_game";
  const NO_PLAY_BY_PLAY = "no_play_by_play";
  const NO_SHIFT_CHART = "no_shift_chart";
  const CLUB_OFF_ICE = "club_off_ice";
  const COVERAGE_HIDDEN = "Coverage counts are hidden until the result is revealed or watched to the end: they would tell the game's length and goals.";
  const ROSTER_UNAVAILABLE = "unavailable";
  const NO_TEAMS = "None of your linked fantasy teams is in this game's season.";
  const LINE_NOTE = "Lines are counted from the play by play up to what you have watched; the official box score may differ.";
  const STATUS_TEXT = {
    scratched: "Scratched",
    no_game: "In no imported box score that day",
    unmatched: "No NHL match",
  };

  function create(ctx) {
    const R = globalThis.ReplayRecap;
    const M = globalThis.ReplayModel;
    // pending is true while the current team's night is loading.
    const panel = { teams: [], night: null, note: "", request: 0, pending: false };

    // load asks for the caller's teams of the game; generation is the
    // page's load generation, so an answer for an earlier game is dropped.
    async function load(gameId, generation) {
      panel.teams = [];
      panel.night = null;
      panel.note = "";
      panel.pending = false;
      renderTeamChoices();
      const request = ++panel.request;
      const result = await query(FANTASY_TEAMS_QUERY, { gameId }, generation, request);
      if (!result) return;
      const teams = result.data?.replayFantasyTeams;
      if (!teams) {
        panel.note = result.errors?.length ? `Fantasy teams unavailable: ${result.errors[0].message}` : "";
        ctx.onChange();
        return;
      }
      panel.teams = teams;
      renderTeamChoices();
      if (teams.length === 0) {
        panel.note = NO_TEAMS;
        ctx.onChange();
        return;
      }
      await loadNight(gameId, 0, generation);
    }

    async function loadNight(gameId, index, generation) {
      const team = panel.teams[index];
      panel.night = null;
      panel.pending = true;
      panel.note = `Loading ${team.teamName}…`;
      ctx.onChange();
      const request = ++panel.request;
      const variables = { gameId, leagueId: team.leagueId, teamId: team.teamId };
      const result = await query(FANTASY_NIGHT_QUERY, variables, generation, request);
      if (!result) return;
      panel.pending = false;
      panel.night = result.data?.replayFantasyNight ?? null;
      panel.note = panel.night ? "" : `Fantasy team unavailable: ${result.errors?.[0]?.message ?? "not found"}`;
      ctx.onChange();
    }

    // query returns the GraphQL answer, or null when a later load or team
    // choice superseded it or the request failed (the note says so).
    async function query(text, variables, generation, request) {
      let result;
      try {
        result = await ctx.graphql(text, variables);
      } catch (error) {
        if (current(generation, request)) {
          panel.pending = false;
          panel.note = `Fantasy teams unavailable: ${error.message}`;
          ctx.onChange();
        }
        return null;
      }
      return current(generation, request) ? result : null;
    }

    const current = (generation, request) => generation === ctx.generation() && request === panel.request;

    function renderTeamChoices() {
      const select = ctx.byId("fantasy-team");
      select.replaceChildren(...panel.teams.map((t, i) => {
        const option = ctx.node("option", "", `${t.teamName} (${t.leagueName})`);
        option.value = String(i);
        return option;
      }));
      select.value = "0";
      select.hidden = panel.teams.length < 2;
    }

    function chooseTeam(gameId, index) {
      if (index >= 0 && index < panel.teams.length) loadNight(gameId, index, ctx.generation());
    }

    // fantasyPlayerIds is the NHL IDs of the night's players dressed in the
    // game, or null without a night.
    function fantasyPlayerIds() {
      if (!panel.night) return null;
      return new Set(panel.night.players.filter((p) => p.status === IN_GAME).map((p) => p.nhlPlayerId));
    }

    // render draws the recap, fantasy and data panels up to the horizon.
    function render(limit, players) {
      renderRecap(limit, players);
      renderFantasy(limit);
      renderCoverage(limit);
      renderGaps(limit);
    }

    function renderCoverage(limit) {
      const timeline = ctx.timeline();
      if (limit < timeline.duration) {
        ctx.byId("coverage").replaceChildren(ctx.node("li", "", COVERAGE_HIDDEN));
        return;
      }
      const { coverage, final, issues } = timeline;
      const lines = [
        `${coverage.events} events, ${coverage.locatedEvents} of ${coverage.locatableEvents} locatable events with a recorded location`,
        `${coverage.goalHighlights} of ${coverage.goals} goals with a highlight clip`,
        `${coverage.onIceSeconds} of ${coverage.timedSeconds} seconds with both clubs in the shift chart`,
      ];
      if (final.derived && !final.matches) {
        lines.push(`Derived final ${ctx.scoreText(final.derived)} differs from the recorded ${ctx.scoreText(final.recorded)}`);
      }
      if (issues.length) lines.push(`${issues.length} data issues worked around`);
      ctx.byId("coverage").replaceChildren(...lines.map((line) => ctx.node("li", "", line)));
    }

    function renderGaps(limit) {
      const items = R.visibleGaps(ctx.timeline(), limit).map((gap) => ctx.node("li", "gap", gapText(gap)));
      ctx.byId("gaps").replaceChildren(...items);
    }

    function gapText(gap) {
      const period = ctx.timeline().periods.find((p) => p.number === gap.period);
      const where = `${period ? M.periodLabel(period) : `P${gap.period}`} ${M.formatClock(gap.start)}–${M.formatClock(gap.end)}`;
      if (gap.kind === NO_PLAY_BY_PLAY) return `No play by play: ${where}`;
      if (gap.kind === NO_SHIFT_CHART) return `No shift chart: ${where}`;
      if (gap.kind === CLUB_OFF_ICE) return `${ctx.teamName(gap.teamId)} off the ice in the shift chart: ${where}`;
      return `${gap.kind}: ${where}`;
    }

    function renderRecap(limit, players) {
      const timeline = ctx.timeline();
      const items = R.recap(timeline, limit, players);
      ctx.byId("recap").replaceChildren(...items.map((item) => recapItem(item)));
      const notes = [];
      if (limit < timeline.duration) notes.push(`Up to what you have watched (${ctx.timeText(limit)}).`);
      if (players !== null) notes.push("Goals and penalties of the selected players only.");
      if (timeline.events.length === 0) notes.push("No play by play: nothing to recap.");
      ctx.byId("recap-note").textContent = notes.join(" ");
    }

    function recapItem(item) {
      const li = ctx.node("li", `recap-item ${item.kind}`);
      const time = ctx.node("button", "seek", recapTime(item));
      time.type = "button";
      time.addEventListener("click", () => ctx.seek(item.event ? item.event.gameSecond : item.gameSecond));
      li.append(time, ctx.node("span", "summary", recapText(item)));
      return li;
    }

    // recapTime labels a period's end with that period's clock (its game
    // second reads as the next period's 00:00 on the scoreboard).
    function recapTime(item) {
      if (item.event) return ctx.eventTime(item.event);
      if (item.kind === "period-end") return `${M.periodLabel(item.period)} ${M.formatClock(item.period.end)}`;
      return "SO";
    }

    function recapText(item) {
      const score = (s) => (s ? ctx.scoreText(s) : "score unknown");
      if (item.kind === "period-end") return `End of ${M.periodLabel(item.period)} · ${score(item.score)}`;
      if (item.kind === "shootout") return `Shootout · ${item.score ? `${ctx.scoreText(item.score)} (SO)` : "score unknown"}`;
      const e = item.event;
      const team = ctx.teamName(e.teamId);
      if (item.kind === "goal") {
        const scorer = e.players.filter((p) => p.role === "scorer").map((p) => ctx.playerName(p.playerId));
        const assists = e.players.filter((p) => p.role.startsWith("assist")).map((p) => ctx.playerName(p.playerId));
        const credit = assists.length ? `${scorer.join(", ")} (${assists.join(", ")})` : scorer.join(", ");
        return ["Goal", team, credit, ctx.scoreText(e.score)].filter(Boolean).join(" · ");
      }
      const offender = e.players.filter((p) => p.role === "committedBy").map((p) => ctx.playerName(p.playerId)).join(", ");
      const infraction = e.penalty ? `${e.penalty.descKey} ${e.penalty.minutes} min` : "";
      return ["Penalty", team, offender, infraction].filter(Boolean).join(" · ");
    }

    function renderFantasy(limit) {
      const night = panel.night;
      const list = ctx.byId("fantasy-players");
      if (!night) {
        list.replaceChildren();
        ctx.byId("fantasy-note").textContent = panel.note;
        return;
      }
      if (night.roster === ROSTER_UNAVAILABLE) {
        list.replaceChildren();
        ctx.byId("fantasy-note").textContent =
          `No roster snapshot of ${night.team.teamName} for ${night.date}: another day's roster is never shown.`;
        return;
      }
      list.replaceChildren(...night.players.map((p) => fantasyItem(p, limit)));
      ctx.byId("fantasy-note").textContent = `${night.team.teamName} (${night.team.leagueName}) on ${night.date}. ${LINE_NOTE}`;
    }

    function fantasyItem(player, limit) {
      const name = player.name || `Yahoo player ${player.yahooPlayerId}`;
      const li = ctx.node("li", `fantasy-player ${player.status}`);
      li.append(ctx.node("span", "name", `${name} (${player.selectedPosition})`));
      if (player.status === IN_GAME) {
        li.append(ctx.node("span", "line", `${ctx.teamName(player.teamId)} · ${lineText(player.nhlPlayerId, limit)}`));
      } else if (player.status === "other_game") {
        const link = ctx.node("a", "other-game", "Plays in another game that day");
        link.href = ctx.gameLink(player.otherGameId);
        li.append(link);
      } else {
        const club = player.teamId !== null ? ctx.teamName(player.teamId) : "";
        li.append(ctx.node("span", "tag", [STATUS_TEXT[player.status] ?? player.status, club].filter(Boolean).join(" · ")));
      }
      return li;
    }

    function lineText(playerId, limit) {
      const line = R.playerLine(ctx.timeline(), playerId, limit);
      if (ctx.isGoalie(playerId)) return `SV ${line.saves} · GA ${line.goalsAgainst}`;
      return `G ${line.goals} · A ${line.assists} · SOG ${line.shots} · HIT ${line.hits} · BLK ${line.blocks} · PIM ${line.pim}`;
    }

    // nightPending tells whether the chosen team's night is still loading,
    // so the page keeps a chosen fantasy filter across a team switch.
    const nightPending = () => panel.pending;

    return { load, chooseTeam, fantasyPlayerIds, nightPending, render };
  }

  const panels = { create, FANTASY_TEAMS_QUERY, FANTASY_NIGHT_QUERY };
  if (typeof module !== "undefined" && module.exports) module.exports = panels;
  else root.ReplayPanels = panels;
})(typeof globalThis !== "undefined" ? globalThis : this);
