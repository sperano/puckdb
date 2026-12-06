"use strict";
// Tests of the replay page (app.js) through the fake DOM of harness_test.js.
// Run by TestClientScript (node --test).

const test = require("node:test");
const assert = require("node:assert/strict");
const F = require("./fixture_test.js");
const { createPage, respond, respondTo, requestsFor, settle, tick } = require("./harness_test.js");

const SEARCH = `?game=${F.GAME_ID}`;
// TICK_GAME_SECONDS is the game time one timer tick advances at the page's
// default 10× speed (250 ms ticks).
const TICK_GAME_SECONDS = 2.5;

async function loadedPage(data = { replayTimeline: F.timeline(), boxscore: F.boxscore() }, errors) {
  const page = createPage(SEARCH);
  respond(page, 0, errors ? { data, errors } : { data });
  await settle();
  return page;
}

function scrubTo(page, t) {
  const scrub = page.el("scrub");
  scrub.value = String(t);
  scrub.dispatch("input");
}

const eventTexts = (page) => page.el("events").children.map((c) => c.text);
const markerClasses = (page) => page.el("markers").children.map((c) => c.getAttribute("class"));

test("loads the ?game= game and renders the opening faceoff", async () => {
  const page = await loadedPage();
  assert.equal(requestsFor(page, "replayTimeline").length, 1);
  assert.equal(page.requests[0].url, "/graphql/query");
  assert.deepEqual(page.requests[0].body.variables, { gameId: F.GAME_ID });
  assert.equal(page.el("replay").hidden, false);
  assert.equal(page.el("status").textContent, "");
  assert.equal(page.el("matchup").textContent, "AWY @ HOM");
  assert.equal(page.el("score").textContent, "AWY 0 – 0 HOM");
  assert.equal(page.el("clock").textContent, "P1 00:00");
  assert.equal(page.el("scrub").max, String(F.DURATION));
  assert.deepEqual(page.el("home-on-ice").children.map((c) => c.textContent), ["#1 Gus Home (G)", "#11 Hal Home", "#12 Hugo Home"]);
  assert.deepEqual(markerClasses(page), ["marker faceoff home latest"]);
});

test("scrubbing moves the score, clock, markers, events and on-ice lists", async () => {
  const page = await loadedPage();
  scrubTo(page, 330);
  assert.equal(page.el("clock").textContent, "P1 05:30");
  assert.equal(page.el("score").textContent, "AWY 0 – 1 HOM");
  // The faceoff at 00:00 is older than the marker window.
  assert.deepEqual(markerClasses(page), ["marker goal home", "marker shot away latest"]);
  assert.match(eventTexts(page)[0], /^P1 05:30 shot-on-goal · AWY · #21 Al Away \(shooter\)/);
  scrubTo(page, 700);
  assert.deepEqual(page.el("away-on-ice").children.map((c) => c.textContent), ["#30 Gil Away (G)", "#23 Abe Away"]);
  assert.deepEqual(markerClasses(page), []);
});

test("a period boundary reads as the next period's start, and the end as the last period's end", async () => {
  const page = await loadedPage();
  scrubTo(page, F.PERIOD);
  assert.equal(page.el("clock").textContent, "P2 00:00");
  scrubTo(page, F.DURATION - 1);
  assert.equal(page.el("clock").textContent, "OT 04:59");
  assert.equal(page.el("shootout-panel").hidden, true);
});

test("the shootout shows at the end with the derived final score", async () => {
  const page = await loadedPage();
  scrubTo(page, F.DURATION);
  assert.equal(page.el("clock").textContent, "SO");
  assert.equal(page.el("score").textContent, "AWY 1 – 2 HOM (SO)");
  assert.equal(page.el("shootout-panel").hidden, false);
  assert.deepEqual(page.el("home-on-ice").children, []);
  assert.equal(page.el("on-ice-note").textContent, "Shootout: the shift chart has no on-ice players.");
  assert.deepEqual(page.el("shootout").children.map((c) => c.textContent), ["AWY · #23 Abe Away · no goal", "HOM · #11 Hal Home · goal, winner"]);
  assert.match(eventTexts(page)[0], /^SO goal · HOM/);
});

test("play advances game time per tick, pauses, and stops at the end", async () => {
  const page = await loadedPage();
  page.el("play").dispatch("click");
  assert.equal(page.el("play").textContent, "Pause");
  assert.equal(page.timers.size, 1);
  tick(page);
  tick(page);
  assert.equal(page.el("scrub").value, String(Math.floor(2 * TICK_GAME_SECONDS)));
  page.el("play").dispatch("click");
  assert.equal(page.el("play").textContent, "Play");
  assert.equal(page.timers.size, 0);

  scrubTo(page, F.DURATION - 1);
  page.el("play").dispatch("click");
  tick(page);
  assert.equal(page.el("scrub").value, String(F.DURATION));
  assert.equal(page.timers.size, 0);
  assert.equal(page.el("play").textContent, "Play");
  page.el("play").dispatch("click");
  assert.equal(page.el("scrub").value, "0");
});

test("the speed selector scales each tick", async () => {
  const page = await loadedPage();
  page.el("speed").value = "30";
  page.el("play").dispatch("click");
  tick(page);
  assert.equal(page.el("scrub").value, "7");
});

test("event filters hide events and markers of a category", async () => {
  const page = await loadedPage();
  const goals = page.el("filters").findAll((c) => c.dataset.category === "goal")[0];
  goals.checked = false;
  goals.dispatch("change");
  scrubTo(page, 330);
  assert.ok(!eventTexts(page).some((text) => / goal · /.test(text)));
  assert.deepEqual(markerClasses(page), ["marker shot away latest"]);
  goals.checked = true;
  goals.dispatch("change");
  assert.ok(eventTexts(page).some((text) => text.startsWith("P1 05:00 goal")));
});

test("the event buttons step between the shown events", async () => {
  const page = await loadedPage();
  page.el("next-event").dispatch("click");
  assert.equal(page.el("scrub").value, "300");
  page.el("next-event").dispatch("click");
  assert.equal(page.el("scrub").value, "330");
  page.el("previous-event").dispatch("click");
  assert.equal(page.el("scrub").value, "300");
});

test("clicking an event's time seeks to it", async () => {
  const page = await loadedPage();
  scrubTo(page, 400);
  const goal = page.el("events").children.find((c) => c.text.startsWith("P1 05:00 goal"));
  goal.children[0].dispatch("click");
  assert.equal(page.el("scrub").value, "300");
});

test("goals link an available clip and say when none is", async () => {
  const page = await loadedPage();
  scrubTo(page, 3 * F.PERIOD + 200);
  const items = page.el("events").children;
  const link = (text) => items.find((c) => c.text.startsWith(text)).findAll((c) => c.tagName === "a")[0];
  const firstGoal = link("P1 05:00 goal");
  assert.equal(firstGoal.href, F.HIGHLIGHT_URL);
  assert.equal(firstGoal.rel, "noopener noreferrer");
  assert.equal(link("P3 10:00 goal"), undefined);
  assert.match(items.find((c) => c.text.startsWith("P3 10:00 goal")).text, /No highlight clip/);
  // A javascript: URL is never linked.
  assert.equal(link("OT 02:00 goal"), undefined);
  assert.match(items.find((c) => c.text.startsWith("OT 02:00 goal")).text, /No highlight clip/);
});

test("missing data is stated: no shift chart, a club off the ice, an unlocated event", async () => {
  const page = await loadedPage();
  scrubTo(page, F.PERIOD + 100);
  assert.equal(page.el("on-ice-note").textContent, "No shift chart for this period.");
  assert.deepEqual(page.el("home-on-ice").children, []);
  assert.match(eventTexts(page)[0], /hit .* no recorded location$/);
  scrubTo(page, F.DURATION - 1);
  assert.equal(page.el("on-ice-note").textContent, "Nobody on the ice in the shift chart for AWY.");
  assert.deepEqual(page.el("gaps").children.map((c) => c.textContent),
    ["No shift chart: P2 00:00–20:00", "AWY off the ice in the shift chart: OT 00:00–05:00"]);
  assert.deepEqual(page.el("coverage").children.map((c) => c.textContent), [
    "12 events, 8 of 9 locatable events with a recorded location",
    "2 of 4 goals with a highlight clip",
    "2400 of 3900 seconds with both clubs in the shift chart",
    "1 data issues worked around",
  ]);
});

test("a final score that differs from the recorded one is reported", async () => {
  const timeline = F.timeline();
  timeline.final = { ...timeline.final, recorded: { home: 3, away: 1 }, matches: false };
  const page = await loadedPage({ replayTimeline: timeline, boxscore: F.boxscore() });
  assert.ok(page.el("coverage").children.some((c) => c.textContent === "Derived final AWY 1 – 2 HOM differs from the recorded AWY 1 – 3 HOM"));
});

test("a game without play by play shows an unknown score", async () => {
  const timeline = { ...F.timeline(), events: [], final: { ...F.timeline().final, derived: null, matches: false } };
  const page = await loadedPage({ replayTimeline: timeline, boxscore: F.boxscore() });
  assert.equal(page.el("score").textContent, "Score unknown (no play by play)");
  scrubTo(page, F.DURATION);
  assert.equal(page.el("score").textContent, "Score unknown");
});

test("without a box score the page shows player IDs and says so", async () => {
  const errors = [{ message: "game 1: no rows", path: ["boxscore"] }];
  const page = await loadedPage({ replayTimeline: F.timeline(), boxscore: null }, errors);
  assert.equal(page.el("status").textContent, "Player names unavailable: showing player IDs.");
  assert.equal(page.el("matchup").textContent, "Away @ Home");
  assert.deepEqual(page.el("home-on-ice").children.map((c) => c.textContent), ["Player 100 (G)", "Player 101", "Player 102"]);
});

test("an unknown game says it was not found", async () => {
  const errors = [{ message: "game 1: no rows", path: ["boxscore"] }];
  const page = await loadedPage({ replayTimeline: null, boxscore: null }, errors);
  assert.equal(page.el("status").textContent, `Game ${F.GAME_ID} not found.`);
  assert.equal(page.el("replay").hidden, true);
});

test("a timeline error and an HTTP failure are reported", async () => {
  const errors = [{ message: "game exceeds the replay timeline bounds", path: ["replayTimeline"] }];
  const page = await loadedPage({ replayTimeline: null, boxscore: F.boxscore() }, errors);
  assert.equal(page.el("status").textContent, `Could not load game ${F.GAME_ID}: game exceeds the replay timeline bounds`);

  const failed = createPage(SEARCH);
  respond(failed, 0, {}, 500);
  await settle();
  assert.equal(failed.el("status").textContent, `Could not load game ${F.GAME_ID}: HTTP 500`);
  assert.equal(failed.el("replay").hidden, true);
});

test("play pressed while another game loads stops when that load fails", async () => {
  const page = await loadedPage();
  page.el("game-id").value = "2024020034";
  page.el("game-form").dispatch("submit");
  page.el("play").dispatch("click");
  assert.equal(page.timers.size, 1);
  respondTo(page, "replayTimeline", 1, {}, 500);
  await settle();
  assert.equal(page.timers.size, 0);
  assert.equal(page.el("play").textContent, "Play");
  assert.equal(page.el("replay").hidden, true);
});

test("play pressed while another game loads stops when it is not found or loads", async () => {
  const page = await loadedPage();
  page.el("game-id").value = "2024020034";
  page.el("game-form").dispatch("submit");
  page.el("play").dispatch("click");
  respondTo(page, "replayTimeline", 1, { data: { replayTimeline: null, boxscore: null } });
  await settle();
  assert.equal(page.timers.size, 0);
  assert.equal(page.el("status").textContent, "Game 2024020034 not found.");

  page.el("game-id").value = String(F.GAME_ID);
  page.el("game-form").dispatch("submit");
  page.el("play").dispatch("click");
  respondTo(page, "replayTimeline", 2, { data: { replayTimeline: F.timeline(), boxscore: F.boxscore() } });
  await settle();
  assert.equal(page.timers.size, 0);
  assert.equal(page.el("play").textContent, "Play");
  assert.equal(page.el("scrub").value, "0");
});

test("the form validates the game ID and records it in the URL", async () => {
  const page = createPage("");
  assert.equal(page.requests.length, 0);
  page.el("game-id").value = "12x";
  page.el("game-form").dispatch("submit");
  assert.equal(page.el("status").textContent, "Enter a positive NHL game ID, such as 2024020033.");
  assert.equal(page.requests.length, 0);
  page.el("game-id").value = ` ${F.GAME_ID} `;
  page.el("game-form").dispatch("submit");
  assert.deepEqual(page.urls, [SEARCH]);
  assert.deepEqual(page.requests[0].body.variables, { gameId: F.GAME_ID });
});

test("an invalid ?game= is refused without a request", () => {
  const page = createPage("?game=0");
  assert.equal(page.requests.length, 0);
  assert.equal(page.el("status").textContent, "Enter a positive NHL game ID, such as 2024020033.");
});

test("a response for an earlier game is dropped", async () => {
  const page = createPage(SEARCH);
  page.el("game-id").value = "2024020034";
  page.el("game-form").dispatch("submit");
  const second = { ...F.timeline(), game: { ...F.timeline().game, id: 2024020034, date: "2024-10-13" } };
  respond(page, 1, { data: { replayTimeline: second, boxscore: F.boxscore() } });
  await settle();
  respond(page, 0, { data: { replayTimeline: F.timeline(), boxscore: F.boxscore() } });
  await settle();
  assert.equal(page.el("game-meta").textContent, "2024-10-13 · OFF");
});
