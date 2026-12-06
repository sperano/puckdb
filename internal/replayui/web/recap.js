"use strict";
// Pure spoiler-free and recap logic of the rink replay: how far a
// spoiler-free page may show (the horizon), the condensed recap and a
// player's line counted from the events, the player filter. No DOM and no
// network, so the Node tests (recap_test.js) cover every boundary. The
// browser reads it as the ReplayRecap global, Node through module.exports.
//
// The horizon is the game second up to which anything may be shown: the
// furthest second the playhead reached in spoiler-free mode, the whole game
// once revealed. Nothing after it (score, goal, period, gap, coverage
// count) is ever rendered.

(function (root) {
  const SHOOTOUT = "SO";
  const GOAL = "goal";
  const PENALTY = "penalty";
  // REGULATION_PERIODS and REGULATION_SECONDS give the regulation length a
  // spoiler-free scrub bar always shows, so its length never tells whether
  // the game went to overtime.
  const REGULATION_PERIODS = 3;
  const REGULATION_SECONDS = 1200;
  // FINAL_STATES are the game states whose last period has ended.
  const FINAL_STATES = new Set(["OFF", "FINAL"]);
  // Event player roles counted in a line.
  const SCORER = "scorer";
  const ASSISTS = new Set(["assist1", "assist2"]);
  const SHOT_ON_GOAL = "shot-on-goal";
  const BLOCKED_SHOT = "blocked-shot";
  const HIT = "hit";

  const timed = (event) => event.periodType !== SHOOTOUT;

  // horizon is how far the page may show: duration when spoilers are shown
  // (spoilerFree false) or revealed, else the furthest second seen.
  function horizon(timeline, spoilerFree, revealed, seen) {
    if (!spoilerFree || revealed) return timeline.duration;
    return Math.min(Math.max(seen, 0), timeline.duration);
  }

  // scrubLimit is the scrub bar's maximum: the whole game when shown, else
  // the regulation length plus the nominal length of every overtime period
  // the horizon has entered. An overtime decided early ends before its
  // nominal end; the playhead is clamped to the duration there.
  function scrubLimit(timeline, spoilerFree, revealed, seen) {
    if (!spoilerFree || revealed) return timeline.duration;
    let limit = REGULATION_PERIODS * REGULATION_SECONDS;
    for (const p of timeline.periods) {
      if (p.type === SHOOTOUT || p.number <= REGULATION_PERIODS || p.start > seen) continue;
      limit = Math.max(limit, p.start + p.length);
    }
    return limit;
  }

  // visibleGaps keeps the gaps starting at or before the horizon: a gap in
  // a later period would tell that the period exists.
  function visibleGaps(timeline, limit) {
    const start = new Map(timeline.periods.map((p) => [p.number, p.start]));
    return timeline.gaps.filter((g) => start.has(g.period) && start.get(g.period) + g.start <= limit);
  }

  // involves says whether an event names one of players (a Set of player
  // IDs); a null set is no filter.
  const involves = (event, players) => players === null || event.players.some((p) => players.has(p.playerId));

  // periodEnded says whether period p is over by the horizon: its end
  // reached, and for the last timed period of a game not final, never (a
  // live period's end is only its latest event).
  function periodEnded(timeline, p, last, limit) {
    if (p.start + p.end > limit) return false;
    return p !== last || FINAL_STATES.has(timeline.game.state);
  }

  // recap lists the condensed recap up to the horizon: the timed goals and
  // penalties naming one of players (all with a null set), each period's
  // end with the score after it (null without play by play), then the
  // shootout result once the horizon reaches the end of a game decided
  // there.
  function recap(timeline, limit, players) {
    const items = [];
    const periods = timeline.periods.filter((p) => p.type !== SHOOTOUT);
    const last = periods[periods.length - 1];
    const known = timeline.events.length > 0;
    let score = { home: 0, away: 0 };
    for (const p of periods) {
      for (const e of timeline.events) {
        if (e.period !== p.number || e.gameSecond > limit) continue;
        score = e.score;
        if ((e.type === GOAL || e.type === PENALTY) && involves(e, players)) items.push({ kind: e.type, event: e });
      }
      if (periodEnded(timeline, p, last, limit)) {
        items.push({ kind: "period-end", period: p, gameSecond: p.start + p.end, score: known ? score : null });
      }
    }
    if (timeline.shootout.length > 0 && limit >= timeline.duration) {
      items.push({ kind: "shootout", gameSecond: timeline.duration, score: timeline.final.derived });
    }
    return items;
  }

  // playerLine counts one player's timed events up to the horizon: goals,
  // assists, shots on goal (goals included), hits, blocked shots, penalty
  // minutes, and as a goalie saves and goals against. Counted from the play
  // by play, so it can differ from the official box score.
  function playerLine(timeline, playerId, limit) {
    const line = { goals: 0, assists: 0, shots: 0, hits: 0, blocks: 0, pim: 0, saves: 0, goalsAgainst: 0 };
    for (const e of timeline.events) {
      if (e.gameSecond > limit) break;
      if (!timed(e)) continue;
      for (const p of e.players) {
        if (p.playerId === playerId) countRole(line, e, p.role);
      }
    }
    return line;
  }

  function countRole(line, e, role) {
    if (e.type === GOAL) {
      if (role === SCORER) { line.goals++; line.shots++; }
      if (ASSISTS.has(role)) line.assists++;
      if (role === "goalie") line.goalsAgainst++;
    } else if (e.type === SHOT_ON_GOAL) {
      if (role === "shooter") line.shots++;
      if (role === "goalie") line.saves++;
    } else if (e.type === HIT && role === "hitter") {
      line.hits++;
    } else if (e.type === BLOCKED_SHOT && role === "blocker") {
      line.blocks++;
    } else if (e.type === PENALTY && role === "committedBy") {
      line.pim += e.penalty?.minutes ?? 0;
    }
  }

  // nextEvent is the game second of the first event after floor(t), any
  // kind: a spoiler-free step ignores the filters, so a step that does
  // nothing never tells that no goal (or no event of a player) is left.
  function nextEvent(timeline, t) {
    const second = Math.floor(t);
    const next = timeline.events.find((e) => e.gameSecond > second);
    return next ? next.gameSecond : null;
  }

  // playerClub is a player's club in the game from the on-ice segments, or
  // null when the shift chart never has the player on the ice.
  function playerClub(timeline, playerId) {
    const { segments, game } = timeline;
    const on = (club) => club.skaters.includes(playerId) || club.goalies.includes(playerId);
    for (const s of segments) {
      if (on(s.home)) return game.homeTeamId;
      if (on(s.away)) return game.awayTeamId;
    }
    return null;
  }

  const recapModel = { horizon, scrubLimit, visibleGaps, involves, recap, playerLine, nextEvent, playerClub };
  if (typeof module !== "undefined" && module.exports) module.exports = recapModel;
  else root.ReplayRecap = recapModel;
})(typeof globalThis !== "undefined" ? globalThis : this);
