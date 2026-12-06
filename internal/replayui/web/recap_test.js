"use strict";
// Tests of the spoiler-free horizon, recap and player lines (recap.js). Run
// by TestClientScript (node --test).

const test = require("node:test");
const assert = require("node:assert/strict");
const R = require("./recap.js");
const F = require("./fixture_test.js");

const REGULATION = 3 * F.PERIOD;

// regulationOnly is the fixture game decided in regulation: no overtime, no
// shootout, so its scrub limit can be compared with the overtime game's.
function regulationOnly() {
  const timeline = F.timeline();
  return {
    ...timeline,
    periods: timeline.periods.filter((p) => p.number <= 3),
    duration: REGULATION,
    events: timeline.events.filter((e) => e.period <= 3),
    shootout: [],
    gaps: timeline.gaps.filter((g) => g.period <= 3),
  };
}

// recapKeys reduces recap items to comparable strings.
const recapKeys = (items) => items.map((i) => (i.event ? `${i.kind}@${i.event.gameSecond}` : `${i.kind}@${i.gameSecond}`));

test("horizon is the furthest second seen while spoiler-free, the whole game otherwise", () => {
  const timeline = F.timeline();
  assert.equal(R.horizon(timeline, false, false, 10), F.DURATION);
  assert.equal(R.horizon(timeline, true, false, 330), 330);
  assert.equal(R.horizon(timeline, true, false, F.DURATION + 50), F.DURATION);
  assert.equal(R.horizon(timeline, true, false, -1), 0);
  assert.equal(R.horizon(timeline, true, true, 330), F.DURATION);
});

test("a spoiler-free scrub bar is regulation long until overtime starts, whether or not the game has one", () => {
  const overtime = F.timeline();
  const regulation = regulationOnly();
  for (const seen of [0, 1000, REGULATION - 1]) {
    assert.equal(R.scrubLimit(overtime, true, false, seen), REGULATION, `seen ${seen}`);
    assert.equal(R.scrubLimit(regulation, true, false, seen), REGULATION, `seen ${seen}`);
  }
  assert.equal(R.scrubLimit(overtime, true, false, REGULATION), REGULATION + F.OVERTIME);
  assert.equal(R.scrubLimit(regulation, true, false, REGULATION), REGULATION);
  assert.equal(R.scrubLimit(overtime, true, true, 0), F.DURATION, "revealed");
  assert.equal(R.scrubLimit(overtime, false, false, 0), F.DURATION, "spoilers shown");
});

test("a scrub bar keeps an overtime decided early at its nominal length", () => {
  const timeline = F.timeline();
  const early = { ...timeline, periods: timeline.periods.map((p) => (p.number === 4 ? { ...p, end: 120 } : p)), duration: REGULATION + 120 };
  assert.equal(R.scrubLimit(early, true, false, REGULATION), REGULATION + F.OVERTIME);
});

test("visibleGaps hides a gap until the horizon reaches it", () => {
  const timeline = F.timeline();
  assert.deepEqual(R.visibleGaps(timeline, F.PERIOD - 1), []);
  assert.deepEqual(R.visibleGaps(timeline, F.PERIOD).map((g) => g.kind), ["no_shift_chart"]);
  assert.deepEqual(R.visibleGaps(timeline, REGULATION - 1).map((g) => g.kind), ["no_shift_chart"]);
  assert.deepEqual(R.visibleGaps(timeline, REGULATION).map((g) => g.kind), ["no_shift_chart", "club_off_ice"]);
});

test("recap stops at the horizon and ends a period only once it is over", () => {
  const timeline = F.timeline();
  assert.deepEqual(recapKeys(R.recap(timeline, 299, null)), []);
  assert.deepEqual(recapKeys(R.recap(timeline, 330, null)), ["goal@300"]);
  const firstPeriod = R.recap(timeline, F.PERIOD, null);
  assert.deepEqual(recapKeys(firstPeriod), ["goal@300", "period-end@1200"]);
  assert.deepEqual(firstPeriod[1].score, { home: 1, away: 0 });
  assert.equal(firstPeriod[1].period.number, 1);
});

test("the full recap ends every period and the shootout with the derived final score", () => {
  const items = R.recap(F.timeline(), F.DURATION, null);
  assert.deepEqual(recapKeys(items), [
    "goal@300", "period-end@1200", "period-end@2400", "goal@3000", "period-end@3600",
    "goal@3720", "period-end@3900", "shootout@3900",
  ]);
  assert.deepEqual(items[4].score, { home: 1, away: 1 });
  assert.deepEqual(items[7].score, { home: 2, away: 1 });
});

test("recap keeps the selected players' goals and penalties, and every period end", () => {
  const timeline = F.timeline();
  timeline.events.splice(6, 0, {
    ...timeline.events[6], seq: 50, eventId: 51, clock: 50, gameSecond: F.PERIOD + 50, type: "penalty",
    teamId: F.HOME, players: [{ playerId: 103, role: "committedBy" }, { playerId: 202, role: "drawnBy" }],
    penalty: { descKey: "tripping", minutes: 2 },
  });
  assert.deepEqual(recapKeys(R.recap(timeline, REGULATION, new Set([202]))),
    ["period-end@1200", "penalty@1250", "period-end@2400", "goal@3000", "period-end@3600"]);
  assert.deepEqual(recapKeys(R.recap(timeline, REGULATION, new Set([101]))),
    ["goal@300", "period-end@1200", "period-end@2400", "period-end@3600"]);
});

test("a game in progress never ends its last period, and no play by play leaves period scores unknown", () => {
  const live = { ...F.timeline(), game: { ...F.timeline().game, state: "LIVE" } };
  assert.deepEqual(recapKeys(R.recap(live, F.DURATION, null)).filter((k) => k.startsWith("period-end")),
    ["period-end@1200", "period-end@2400", "period-end@3600"]);
  const empty = { ...regulationOnly(), events: [] };
  const items = R.recap(empty, REGULATION, null);
  assert.deepEqual(recapKeys(items), ["period-end@1200", "period-end@2400", "period-end@3600"]);
  assert.deepEqual(items.map((i) => i.score), [null, null, null]);
});

// lineTimeline gives player 101 and goalie 200 one event of each counted
// kind in period 1, a shootout goal that must not count, and nothing else.
function lineTimeline() {
  const timeline = F.timeline();
  const base = timeline.events[3];
  const at = (seq, clock, type, players, fields = {}) => ({ ...base, seq, eventId: 100 + seq, clock, gameSecond: clock, type, players, ...fields });
  const events = [
    at(0, 10, "goal", [{ playerId: 101, role: "scorer" }, { playerId: 102, role: "assist1" }, { playerId: 200, role: "goalie" }]),
    at(1, 20, "goal", [{ playerId: 102, role: "scorer" }, { playerId: 101, role: "assist2" }, { playerId: 200, role: "goalie" }]),
    at(2, 30, "shot-on-goal", [{ playerId: 101, role: "shooter" }, { playerId: 200, role: "goalie" }]),
    at(3, 40, "missed-shot", [{ playerId: 101, role: "shooter" }]),
    at(4, 50, "hit", [{ playerId: 101, role: "hitter" }, { playerId: 201, role: "hittee" }]),
    at(5, 55, "hit", [{ playerId: 201, role: "hitter" }, { playerId: 101, role: "hittee" }]),
    at(6, 60, "blocked-shot", [{ playerId: 201, role: "shooter" }, { playerId: 101, role: "blocker" }]),
    at(7, 70, "penalty", [{ playerId: 101, role: "committedBy" }], { penalty: { descKey: "hooking", minutes: 2 } }),
    at(8, 80, "penalty", [{ playerId: 101, role: "drawnBy" }], { penalty: { descKey: "slashing", minutes: 2 } }),
    { ...timeline.events[11], players: [{ playerId: 101, role: "scorer" }, { playerId: 200, role: "goalie" }] },
  ];
  return { ...timeline, events };
}

test("playerLine counts each role once, up to the horizon, without the shootout", () => {
  const timeline = lineTimeline();
  assert.deepEqual(R.playerLine(timeline, 101, F.DURATION),
    { goals: 1, assists: 1, shots: 2, hits: 1, blocks: 1, pim: 2, saves: 0, goalsAgainst: 0 });
  assert.deepEqual(R.playerLine(timeline, 101, 29),
    { goals: 1, assists: 1, shots: 1, hits: 0, blocks: 0, pim: 0, saves: 0, goalsAgainst: 0 });
  assert.deepEqual(R.playerLine(timeline, 200, F.DURATION),
    { goals: 0, assists: 0, shots: 0, hits: 0, blocks: 0, pim: 0, saves: 1, goalsAgainst: 2 });
});

test("nextEvent steps to the next event of any kind, and is null past the last one", () => {
  const timeline = F.timeline();
  assert.equal(R.nextEvent(timeline, 300), 330);
  assert.equal(R.nextEvent(timeline, 330.6), F.PERIOD);
  assert.equal(R.nextEvent(timeline, F.DURATION), null);
});

test("involves matches any named player, and a null set matches every event", () => {
  const goal = F.timeline().events[2];
  assert.equal(R.involves(goal, null), true);
  assert.equal(R.involves(goal, new Set([101])), true);
  assert.equal(R.involves(goal, new Set([202])), false);
});

test("playerClub reads the club from the on-ice segments", () => {
  const timeline = F.timeline();
  assert.equal(R.playerClub(timeline, 103), F.HOME);
  assert.equal(R.playerClub(timeline, 200), F.AWAY);
  assert.equal(R.playerClub(timeline, 999), null);
});
