"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const { selectedEvents, sourceLabel, coverageRows, escapeHTML } = require("./app.js");

test("team and rivalry filters include either side", () => {
  const events = [{ team_id: 1 }, { team_id: 2 }, { team_id: 3 }];
  assert.deepEqual(selectedEvents(events, "1", "2"), events.slice(0, 2));
  assert.deepEqual(selectedEvents(events, "", ""), events);
});

test("game sources become replay labels and moves stay identifiable", () => {
  assert.equal(sourceLabel({ kind: "game", key: "game:2026020123" }), "Replay game 2026020123");
  assert.equal(sourceLabel({ kind: "move", key: "465.l.7.tr.12" }), "Move 465.l.7.tr.12");
});

test("coverage keeps complete, partial and missing counts distinct", () => {
  const rows = coverageRows({
    standings_captured_dates: 2, standings_partial_dates: 1, standings_missing_dates: 4,
    roster_captured_dates: 3, roster_partial_dates: 2, roster_missing_dates: 2,
    nhl_final_games: 9, nhl_unfinished_games: 1
  });
  assert.deepEqual(rows[0], ["Standings", 2, 1, 4]);
  assert.deepEqual(rows[2], ["Final NHL games", 9, 0, 1]);
});

test("imported names are escaped before HTML rendering", () => {
  assert.equal(escapeHTML('<img src=x onerror="bad">'), "&lt;img src=x onerror=&quot;bad&quot;&gt;");
});
