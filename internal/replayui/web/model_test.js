"use strict";
// Tests of the playback logic (model.js): time boundaries, missing data and
// highlight links. Run by TestClientScript (node --test).

const test = require("node:test");
const assert = require("node:assert/strict");
const M = require("./model.js");
const F = require("./fixture_test.js");

const ALL = new Set(M.CATEGORIES.map((c) => c.key));
const at = (t) => {
  const where = M.periodAt(F.timeline(), t);
  return where && { period: where.period.number, clock: where.clock };
};

test("periodAt places period boundaries at the next period's start and the end at the last period's end", () => {
  assert.deepEqual(at(0), { period: 1, clock: 0 });
  assert.deepEqual(at(F.PERIOD - 1), { period: 1, clock: F.PERIOD - 1 });
  assert.deepEqual(at(F.PERIOD - 0.5), { period: 1, clock: F.PERIOD - 1 });
  assert.deepEqual(at(F.PERIOD), { period: 2, clock: 0 });
  assert.deepEqual(at(3 * F.PERIOD), { period: 4, clock: 0 });
  assert.deepEqual(at(F.DURATION), { period: 4, clock: F.OVERTIME });
});

test("periodAt clamps outside the game and is null without a timed period", () => {
  assert.deepEqual(at(-5), { period: 1, clock: 0 });
  assert.deepEqual(at(F.DURATION + 100), { period: 4, clock: F.OVERTIME });
  const shootoutOnly = { ...F.timeline(), periods: [{ number: 5, type: "SO", start: 0, end: 0, length: 0 }], duration: 0 };
  assert.equal(M.periodAt(shootoutOnly, 0), null);
});

test("scoreAt counts every event up to and including t", () => {
  const timeline = F.timeline();
  assert.deepEqual(M.scoreAt(timeline, 0), { home: 0, away: 0 });
  assert.deepEqual(M.scoreAt(timeline, 299), { home: 0, away: 0 });
  assert.deepEqual(M.scoreAt(timeline, 300), { home: 1, away: 0 });
  assert.deepEqual(M.scoreAt(timeline, 2 * F.PERIOD + 600), { home: 1, away: 1 });
  assert.deepEqual(M.scoreAt(timeline, F.DURATION), { home: 1, away: 1 });
});

test("scoreAt is unknown without play by play", () => {
  assert.equal(M.scoreAt({ ...F.timeline(), events: [] }, 100), null);
});

test("segmentAt follows [start, end) and takes the segment ending at the period's end", () => {
  const timeline = F.timeline();
  assert.equal(M.segmentAt(timeline, 0), 0);
  assert.equal(M.segmentAt(timeline, 599), 0);
  assert.equal(M.segmentAt(timeline, 600), 1);
  assert.equal(M.segmentAt(timeline, F.PERIOD - 1), 1);
  assert.equal(M.segmentAt(timeline, F.DURATION), 3);
});

test("segmentAt is -1 where the shift chart is missing or covers nothing", () => {
  const timeline = F.timeline();
  assert.equal(M.segmentAt(timeline, F.PERIOD), -1);
  assert.equal(M.segmentAt(timeline, F.PERIOD + 500), -1);
  const holed = { ...timeline, segments: [{ ...timeline.segments[0], end: 100 }] };
  assert.equal(M.segmentAt(holed, 200), -1);
  // [0, 100) ends at 100, which is not the period's end: no segment there.
  assert.equal(M.segmentAt(holed, 100), -1);
  assert.equal(M.segmentAt({ ...timeline, periods: [] }, 0), -1);
});

test("gapsAt lists the gaps covering t, bounds included", () => {
  const timeline = F.timeline();
  assert.deepEqual(M.gapsAt(timeline, 500), []);
  assert.deepEqual(M.gapsAt(timeline, F.PERIOD).map((g) => g.kind), ["no_shift_chart"]);
  assert.deepEqual(M.gapsAt(timeline, 2 * F.PERIOD - 1).map((g) => g.kind), ["no_shift_chart"]);
  assert.deepEqual(M.gapsAt(timeline, F.DURATION).map((g) => g.kind), ["club_off_ice"]);
});

test("visibleEvents keeps the enabled categories up to t, the shootout only at the end", () => {
  const timeline = F.timeline();
  assert.deepEqual(M.visibleEvents(timeline, 300, ALL).map((e) => e.seq), [0, 1, 2]);
  const noGoals = new Set([...ALL].filter((k) => k !== "goal"));
  assert.deepEqual(M.visibleEvents(timeline, 400, noGoals).map((e) => e.seq), [0, 1, 3]);
  assert.ok(!M.visibleEvents(timeline, F.DURATION - 1, ALL).some((e) => e.periodType === "SO"));
  assert.deepEqual(M.visibleEvents(timeline, F.DURATION, ALL).filter((e) => e.periodType === "SO").map((e) => e.seq), [10, 11]);
});

test("eventCategory groups the feed's types and puts unknown ones in other", () => {
  assert.equal(M.eventCategory("missed-shot"), "shot");
  assert.equal(M.eventCategory("delayed-penalty"), "penalty");
  assert.equal(M.eventCategory("takeaway"), "turnover");
  assert.equal(M.eventCategory("stoppage"), "other");
});

test("markersAt keeps located events inside the window, both bounds included", () => {
  const events = M.visibleEvents(F.timeline(), F.DURATION, ALL);
  assert.deepEqual(M.markersAt(events, 360, 60).map((e) => e.seq), [2, 3]);
  assert.deepEqual(M.markersAt(events, 361, 60).map((e) => e.seq), [3]);
  // The hit at P2 01:40 has no recorded location: no marker, even at its second.
  assert.deepEqual(M.markersAt(events, F.PERIOD + 100, 60), []);
});

test("adjacentEvent steps to the next and previous event second", () => {
  const events = M.visibleEvents(F.timeline(), F.DURATION, ALL);
  assert.equal(M.adjacentEvent(events, 0, 1), 300);
  assert.equal(M.adjacentEvent(events, 300.5, 1), 330);
  assert.equal(M.adjacentEvent(events, 330, -1), 300);
  assert.equal(M.adjacentEvent(events, 330.5, -1), 330);
  assert.equal(M.adjacentEvent(events, 330.5, 1), F.PERIOD);
  assert.equal(M.adjacentEvent(events, 0, -1), null);
  assert.equal(M.adjacentEvent(events, F.DURATION, 1), null);
});

test("highlightOf links only available http(s) clips of goals", () => {
  const [, faceoff, linked, , , , , unavailable, script] = F.timeline().events;
  assert.deepEqual(M.highlightOf(faceoff), { kind: "none" });
  assert.deepEqual(M.highlightOf(linked), { kind: "available", url: F.HIGHLIGHT_URL });
  assert.deepEqual(M.highlightOf(unavailable), { kind: "unavailable" });
  assert.deepEqual(M.highlightOf({ ...linked, highlight: "unavailable" }), { kind: "unavailable" });
  assert.deepEqual(M.highlightOf(script), { kind: "unavailable" });
  assert.deepEqual(M.highlightOf({ ...linked, highlightUrl: "not a url" }), { kind: "unavailable" });
  assert.deepEqual(M.highlightOf({ ...linked, highlightUrl: "" }), { kind: "unavailable" });
});

test("shootoutReached needs attempts and the playhead at the end", () => {
  const timeline = F.timeline();
  assert.equal(M.shootoutReached(timeline, F.DURATION - 1), false);
  assert.equal(M.shootoutReached(timeline, F.DURATION), true);
  assert.equal(M.shootoutReached({ ...timeline, shootout: [] }, F.DURATION), false);
});

test("formatClock, periodLabel and rinkPoint", () => {
  assert.equal(M.formatClock(0), "00:00");
  assert.equal(M.formatClock(65.9), "01:05");
  assert.equal(M.formatClock(F.PERIOD), "20:00");
  assert.equal(M.formatClock(-3), "00:00");
  assert.equal(M.periodLabel({ number: 2, type: "REG" }), "P2");
  assert.equal(M.periodLabel({ number: 4, type: "OT" }), "OT");
  assert.equal(M.periodLabel({ number: 6, type: "OT" }), "OT3");
  assert.equal(M.periodLabel({ number: 5, type: "SO" }), "SO");
  assert.deepEqual(M.rinkPoint({ x: -100, y: 42 }), { x: 0, y: 0 });
  assert.deepEqual(M.rinkPoint({ x: 100, y: -42 }), { x: 200, y: 84 });
});
