"use strict";
// A synthetic replayTimeline and box score shared by model_test.js and
// app_test.js, shaped like the GraphQL answer: three regulation periods, a
// five-minute overtime ending scoreless, then a shootout. Period 2 has no
// shift chart, so the on-ice lists and the gaps have something missing to
// report.

const HOME = 10;
const AWAY = 20;
const GAME_ID = 2024020033;
const PERIOD = 1200;
const OVERTIME = 300;
const DURATION = 3 * PERIOD + OVERTIME;
const HIGHLIGHT_URL = "https://example.test/clip/1";

const score = (home, away) => ({ home, away });

function event(seq, period, clock, type, fields = {}) {
  const periodType = period === 5 ? "SO" : period === 4 ? "OT" : "REG";
  const start = periodType === "SO" ? DURATION : (period - 1) * PERIOD;
  return {
    seq, eventId: seq + 1, period, periodType, clock, gameSecond: periodType === "SO" ? DURATION : start + clock,
    type, teamId: null, location: null, players: [], score: score(0, 0), shotType: "", reason: "",
    highlight: "not_applicable", highlightUrl: "", segment: -1, ...fields,
  };
}

function timeline() {
  const events = [
    event(0, 1, 0, "period-start"),
    event(1, 1, 0, "faceoff", { teamId: HOME, location: { x: 0, y: 0, zone: "N" }, players: [{ playerId: 101, role: "winner" }, { playerId: 201, role: "loser" }], segment: 0 }),
    event(2, 1, 300, "goal", { teamId: HOME, location: { x: 80, y: -5, zone: "O" }, players: [{ playerId: 101, role: "scorer" }],
      score: score(1, 0), highlight: "available", highlightUrl: HIGHLIGHT_URL, segment: 0 }),
    event(3, 1, 330, "shot-on-goal", { teamId: AWAY, location: { x: -70, y: 10, zone: "O" }, players: [{ playerId: 201, role: "shooter" }], score: score(1, 0), segment: 0 }),
    event(4, 1, 1200, "period-end", { score: score(1, 0) }),
    event(5, 2, 0, "period-start", { score: score(1, 0) }),
    event(6, 2, 100, "hit", { teamId: AWAY, players: [{ playerId: 202, role: "hitter" }], score: score(1, 0) }),
    event(7, 3, 600, "goal", { teamId: AWAY, location: { x: -85, y: 2, zone: "O" }, players: [{ playerId: 202, role: "scorer" }],
      score: score(1, 1), highlight: "unavailable", segment: 2 }),
    event(8, 4, 120, "goal", { teamId: HOME, location: { x: 82, y: 0, zone: "O" }, players: [{ playerId: 102, role: "scorer" }],
      score: score(1, 1), highlight: "available", highlightUrl: "javascript:alert(1)", segment: 3, reason: "overturned" }),
    event(9, 4, OVERTIME, "period-end", { score: score(1, 1) }),
    event(10, 5, 0, "shot-on-goal", { teamId: AWAY, location: { x: -75, y: 0, zone: "O" }, players: [{ playerId: 203, role: "shooter" }], score: score(1, 1) }),
    event(11, 5, 0, "goal", { teamId: HOME, location: { x: 75, y: 0, zone: "O" }, players: [{ playerId: 101, role: "scorer" }], score: score(1, 1), highlight: "unavailable" }),
  ];
  const onIce = (skaters, goalies) => ({ skaters, goalies });
  return {
    game: { id: GAME_ID, date: "2024-10-12", state: "OFF", gameType: "regular_season", homeTeamId: HOME, awayTeamId: AWAY, homeScore: 2, awayScore: 1 },
    periods: [
      { number: 1, type: "REG", start: 0, end: PERIOD, length: PERIOD, shiftChart: true },
      { number: 2, type: "REG", start: PERIOD, end: PERIOD, length: PERIOD, shiftChart: false },
      { number: 3, type: "REG", start: 2 * PERIOD, end: PERIOD, length: PERIOD, shiftChart: true },
      { number: 4, type: "OT", start: 3 * PERIOD, end: OVERTIME, length: OVERTIME, shiftChart: true },
      { number: 5, type: "SO", start: DURATION, end: 0, length: 0, shiftChart: false },
    ],
    duration: DURATION,
    events,
    segments: [
      { period: 1, start: 0, end: 600, home: onIce([101, 102], [100]), away: onIce([201, 202], [200]) },
      { period: 1, start: 600, end: PERIOD, home: onIce([103], [100]), away: onIce([203], [200]) },
      { period: 3, start: 0, end: PERIOD, home: onIce([101], [100]), away: onIce([202], [200]) },
      { period: 4, start: 0, end: OVERTIME, home: onIce([102], [100]), away: onIce([], []) },
    ],
    shootout: [
      { sequence: 1, playerId: 203, teamId: AWAY, shotType: "wrist", goal: false, gameWinner: false },
      { sequence: 2, playerId: 101, teamId: HOME, shotType: "snap", goal: true, gameWinner: true },
    ],
    final: { derived: score(2, 1), recorded: score(2, 1), shootout: score(1, 0), matches: true },
    gaps: [
      { kind: "no_shift_chart", period: 2, start: 0, end: PERIOD, teamId: null },
      { kind: "club_off_ice", period: 4, start: 0, end: OVERTIME, teamId: AWAY },
    ],
    issues: [{ kind: "goal_score_mismatch" }],
    coverage: { events: events.length, locatableEvents: 9, locatedEvents: 8, goals: 4, goalHighlights: 2, shifts: 40, timedSeconds: DURATION, onIceSeconds: 2400 },
  };
}

function boxscore() {
  const player = (playerId, sweaterNumber, firstName, lastName) => ({ playerId, sweaterNumber, firstName, lastName });
  return {
    game: { homeTeamAbbrev: "HOM", awayTeamAbbrev: "AWY" },
    skaters: [player(101, 11, "Hal", "Home"), player(102, 12, "Hugo", "Home"), player(103, 13, "Hank", "Home"),
      player(201, 21, "Al", "Away"), player(202, 22, "Ari", "Away"), player(203, 23, "Abe", "Away")],
    goalies: [player(100, 1, "Gus", "Home"), player(200, 30, "Gil", "Away")],
  };
}

function gameStory() {
  return {
    modelVersion: "winprob-model-v1", modelHash: "model-hash",
    points: [
      { seq: -1, eventId: 0, gameSecond: 0, period: 1, eventType: "", score: score(0, 0), homeProbability: 0.5, terminal: false },
      { seq: 2, eventId: 3, gameSecond: 300, period: 1, eventType: "goal", score: score(1, 0), homeProbability: 0.72, terminal: false },
      { seq: 7, eventId: 8, gameSecond: 3000, period: 3, eventType: "goal", score: score(1, 1), homeProbability: 0.48, terminal: false },
      { seq: 12, eventId: 0, gameSecond: DURATION, period: 5, eventType: "final", score: score(2, 1), homeProbability: 1, terminal: true },
    ],
    turningPoints: [
      { seq: 2, eventId: 3, gameSecond: 300, period: 1, eventType: "goal", teamId: HOME, score: score(1, 0),
        beforeHome: 0.5, afterHome: 0.72, changeHome: 0.22, xg: { expectedGoal: 0.31, goal: true, teamId: HOME } },
      { seq: 7, eventId: 8, gameSecond: 3000, period: 3, eventType: "goal", teamId: AWAY, score: score(1, 1),
        beforeHome: 0.68, afterHome: 0.48, changeHome: -0.2, xg: null },
    ],
    xg: { available: true, modelVersion: "xgmodel-v1", modelHash: "xg-hash", truncated: false },
  };
}

module.exports = { HOME, AWAY, GAME_ID, PERIOD, OVERTIME, DURATION, HIGHLIGHT_URL, timeline, boxscore, gameStory };
