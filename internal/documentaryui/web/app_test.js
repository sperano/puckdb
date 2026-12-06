"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const { selectedEvents, sourceLabel, coverageRows, escapeHTML, latestOnly } = require("./app.js");

test("team and rivalry filters include either side", () => {
  const events = [{ team_id: 1 }, { team_id: 2 }, { team_id: 3 }];
  assert.deepEqual(selectedEvents(events, "1", "2"), events.slice(0, 2));
  assert.deepEqual(selectedEvents(events, "", ""), events);
});

test("game sources become replay labels and moves stay identifiable", () => {
  assert.equal(sourceLabel({ kind: "game", key: "game:2026020123" }), "Replay game 2026020123");
  assert.equal(sourceLabel({ kind: "move", key: "465.l.7.tr.12" }), "Move 465.l.7.tr.12");
});

test("coverage names every evidence state distinctly", () => {
  const rows = coverageRows({
    standings_captured_dates: 2, standings_partial_dates: 1, standings_missing_dates: 4,
    roster_captured_dates: 3, roster_partial_dates: 2, roster_missing_dates: 2,
    nhl_final_games: 9, nhl_unfinished_games: 1,
    undated_transactions: 2, ambiguous_transactions: 3
  });
  assert.deepEqual(rows, [
    ["Standings", [["complete", 2], ["partial", 1], ["missing", 4]]],
    ["Rosters", [["complete", 3], ["partial", 2], ["missing", 2]]],
    ["NHL games", [["final", 9], ["unfinished", 1]]],
    ["Transactions without dates", [["undated", 2]]],
    ["Transaction ordering", [["ambiguous", 3]]]
  ]);
});

test("only the latest story load can update the page or report an error", async () => {
  const pending = new Map();
  const signals = new Map();
  const applied = [];
  const load = latestOnly((id, signal) => new Promise((resolve, reject) => {
    signals.set(id, signal);
    signal.addEventListener("abort", () => reject(new DOMException("superseded", "AbortError")));
    pending.set(id, { resolve, reject });
  }),
    (story) => applied.push(story));

  const oldLoad = load("old");
  const newLoad = load("new");
  assert.equal(signals.get("old").aborted, true);
  assert.equal(signals.get("new").aborted, false);
  pending.get("new").resolve("new story");
  await newLoad;
  await oldLoad;
  assert.deepEqual(applied, ["new story"]);

  const staleFailure = load("stale failure");
  const latest = load("latest");
  await staleFailure;
  pending.get("latest").reject(new Error("current"));
  await assert.rejects(latest, /current/);
});

test("a stale non-abort failure is ignored", async () => {
  const pending = new Map();
  const applied = [];
  const load = latestOnly((id) => new Promise((resolve, reject) => {
    pending.set(id, { resolve, reject });
  }),
    (story) => applied.push(story));

  const stale = load("stale");
  const current = load("current");
  pending.get("stale").reject(new Error("stale failure"));
  await stale;
  assert.deepEqual(applied, []);

  pending.get("current").reject(new Error("current failure"));
  await assert.rejects(current, { name: "Error", message: "current failure" });
});

test("imported names are escaped before HTML rendering", () => {
  assert.equal(escapeHTML('<img src=x onerror="bad">'), "&lt;img src=x onerror=&quot;bad&quot;&gt;");
});
