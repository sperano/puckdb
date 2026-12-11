"use strict";
// Tests of the replay page's spoiler-free mode, player filter, recap and
// fantasy-team panel (app.js, panels.js) through the fake DOM of
// harness_test.js. Run by TestClientScript (node --test).

const test = require("node:test");
const assert = require("node:assert/strict");
const F = require("./fixture_test.js");
const { createPage, respondTo, requestsFor, settle } = require("./harness_test.js");

const SPOILER_FREE = `?game=${F.GAME_ID}&spoilers=hidden`;
const REGULATION = 3 * F.PERIOD;
const OTHER_GAME = 2024020040;
const TEAM = { leagueId: 29249, leagueName: "Pool", teamId: 7, teamName: "Mine", season: 2024 };
const SECOND_TEAM = { ...TEAM, leagueId: 31000, leagueName: "Keeper", teamId: 3, teamName: "Other" };
// LATER_OUTCOMES are texts that only exist after the first goal: the tying
// goal's and the final scores, overtime, the third period and the shootout.
const LATER_OUTCOMES = ["AWY 1 – 1 HOM", "AWY 1 – 2 HOM", "(SO)", "OT", "P3", "Shootout", "goals with a highlight clip"];

async function loadedPage(search = SPOILER_FREE) {
  const page = createPage(search);
  respondTo(page, "replayTimeline", 0, { data: { replayTimeline: F.timeline(), boxscore: F.boxscore() } });
  await settle();
  return page;
}

function scrubTo(page, t) {
  const scrub = page.el("scrub");
  scrub.value = String(t);
  scrub.dispatch("input");
}

// pageText is the text of every element of the page.
const pageText = (page) => [...page.elements.values()].map((e) => e.text).join("\n");
const texts = (page, id) => page.el(id).children.map((c) => c.text);

// night is a replayFantasyNight answer with one player of each status.
function night(fields = {}) {
  const player = (yahooPlayerId, nhlPlayerId, name, selectedPosition, status, teamId = null, otherGameId = null) =>
    ({ yahooPlayerId, nhlPlayerId, name, selectedPosition, status, teamId, otherGameId });
  return {
    team: TEAM, date: "2024-10-12", roster: "available",
    players: [
      player(1, 101, "Hal Home", "C", "in_game", F.HOME),
      player(2, 200, "Gil Away", "G", "in_game", F.AWAY),
      player(3, 203, "Abe Away", "BN", "scratched", F.AWAY),
      player(4, 301, "Otto Other", "D", "other_game", 99, OTHER_GAME),
      player(5, 302, "Idle Ian", "IR", "no_game"),
      player(6, null, "", "BN", "unmatched"),
    ],
    ...fields,
  };
}

async function fantasyPage(answer = { data: { replayFantasyNight: night() } }, search = SPOILER_FREE) {
  const page = await loadedPage(search);
  respondTo(page, "replayFantasyTeams", 0, { data: { replayFantasyTeams: [TEAM] } });
  await settle();
  respondTo(page, "replayFantasyNight", 0, answer);
  await settle();
  return page;
}

test("a spoiler-free page shows nothing past the furthest second watched", async () => {
  const page = await loadedPage();
  assert.equal(page.el("spoiler-free").checked, true);
  assert.equal(page.el("reveal").hidden, false);
  assert.equal(page.el("scrub").max, String(REGULATION), "the bar does not tell the game went to overtime");
  assert.deepEqual(texts(page, "gaps"), []);
  assert.deepEqual(texts(page, "coverage"), ["Coverage counts are hidden until the result is revealed or watched to the end: they would tell the game's length and goals."]);
  assert.deepEqual(texts(page, "recap"), []);
  for (const t of [0, 330, F.PERIOD + 100]) {
    scrubTo(page, t);
    const text = pageText(page);
    for (const outcome of LATER_OUTCOMES) assert.ok(!text.includes(outcome), `"${outcome}" shown at ${t}`);
  }
});

test("win probability and turning points obey the spoiler horizon", async () => {
  const page = createPage(SPOILER_FREE);
  respondTo(page, "replayTimeline", 0, { data: { replayTimeline: F.timeline(), gameStory: F.gameStory(), boxscore: F.boxscore() } });
  await settle();
  assert.equal(page.el("story-panel").hidden, false);
  assert.deepEqual(texts(page, "turning-points"), []);
  assert.equal(page.el("story-chart").children[0].getAttribute("points"), "0,60");
  scrubTo(page, 300);
  assert.equal(texts(page, "turning-points").length, 1);
  assert.match(texts(page, "turning-points")[0], /xG 31.0%/);
  assert.ok(!pageText(page).includes("fell 20.0 points"));
  scrubTo(page, 3000);
  assert.equal(texts(page, "turning-points").length, 2);
  assert.match(texts(page, "turning-points")[0], /Home chance rose 22\.0 points/);
  assert.match(texts(page, "turning-points")[1], /Home chance fell 20\.0 points/);
  assert.equal(page.el("story-chart").children[0].getAttribute("points"), "0,60 33.33333333333333,33.6 333.33333333333337,62.400000000000006");
});

test("what was watched stays revealed after scrubbing back, and overtime appears once reached", async () => {
  const page = await loadedPage();
  scrubTo(page, F.PERIOD);
  scrubTo(page, 0);
  assert.equal(page.el("score").textContent, "AWY 0 – 0 HOM");
  assert.deepEqual(texts(page, "recap"), ["P1 05:00 Goal · HOM · #11 Hal Home · AWY 0 – 1 HOM", "P1 20:00 End of P1 · AWY 0 – 1 HOM"]);
  assert.deepEqual(texts(page, "gaps"), ["No shift chart: P2 00:00–20:00"]);
  assert.equal(page.el("recap-note").textContent, "Up to what you have watched (P2 00:00).");
  scrubTo(page, REGULATION);
  assert.equal(page.el("scrub").max, String(REGULATION + F.OVERTIME));
  assert.deepEqual(texts(page, "gaps"), ["No shift chart: P2 00:00–20:00", "AWY off the ice in the shift chart: OT 00:00–05:00"]);
});

test("a recap item seeks to its event, and a period end to that period's end", async () => {
  const page = await loadedPage(`?game=${F.GAME_ID}`);
  const seekButton = (n) => page.el("recap").children[n].children[0];
  seekButton(1).dispatch("click");
  assert.equal(page.el("scrub").value, String(F.PERIOD));
  assert.equal(page.el("clock").textContent, "P2 00:00");
  seekButton(0).dispatch("click");
  assert.equal(page.el("scrub").value, "300");
  assert.equal(page.el("clock").textContent, "P1 05:00");
});

test("reveal shows the result, the coverage and the whole recap", async () => {
  const page = await loadedPage();
  page.el("reveal").dispatch("click");
  assert.equal(page.el("reveal").hidden, true);
  assert.equal(page.el("scrub").max, String(F.DURATION));
  assert.equal(page.el("score").textContent, "AWY 0 – 0 HOM", "the playhead does not move");
  assert.equal(texts(page, "coverage")[1], "2 of 4 goals with a highlight clip");
  assert.deepEqual(texts(page, "recap").slice(-2), ["OT 05:00 End of OT · AWY 1 – 1 HOM", "SO Shootout · AWY 1 – 2 HOM (SO)"]);
  assert.equal(page.el("recap-note").textContent, "");
});

test("a spoiler-free step ignores the filters, so it never tells that no goal is left", async () => {
  const page = await loadedPage();
  for (const box of page.el("filters").findAll((c) => c.dataset.category && c.dataset.category !== "goal")) {
    box.checked = false;
    box.dispatch("change");
  }
  scrubTo(page, 330);
  page.el("next-event").dispatch("click");
  assert.equal(page.el("clock").textContent, "P2 00:00", "the period end, not the next goal");
  page.el("reveal").dispatch("click");
  page.el("next-event").dispatch("click");
  assert.equal(page.el("clock").textContent, "P3 10:00", "revealed: the next goal");
});

test("spoiler-free mode can be turned on and off, and links keep it", async () => {
  const page = await loadedPage(`?game=${F.GAME_ID}`);
  assert.equal(page.el("spoiler-free").checked, false);
  assert.equal(page.el("reveal").hidden, true);
  assert.equal(page.el("scrub").max, String(F.DURATION));
  scrubTo(page, 330);
  page.el("spoiler-free").checked = true;
  page.el("spoiler-free").dispatch("change");
  assert.deepEqual(page.urls, [SPOILER_FREE]);
  assert.deepEqual(texts(page, "recap"), ["P1 05:00 Goal · HOM · #11 Hal Home · AWY 0 – 1 HOM"], "the horizon starts at the playhead");
  assert.equal(page.el("scrub").max, String(REGULATION));
  page.el("game-id").value = "2024020034";
  page.el("game-form").dispatch("submit");
  assert.equal(page.urls[1], "?game=2024020034&spoilers=hidden");
  page.el("spoiler-free").checked = false;
  page.el("spoiler-free").dispatch("change");
  assert.equal(page.urls[2], "?game=2024020034");
});

test("the player filter keeps one player's events, markers and recap", async () => {
  const page = await loadedPage(`?game=${F.GAME_ID}`);
  const options = page.el("player-filter").children.map((o) => [o.value, o.textContent]);
  assert.deepEqual(options.slice(0, 3), [["", "All players"], ["101", "HOM #11 Hal Home"], ["102", "HOM #12 Hugo Home"]]);
  page.el("player-filter").dispatch("change", { target: { value: "202" } });
  scrubTo(page, 2 * F.PERIOD + 600);
  assert.deepEqual(page.el("events").children.map((c) => c.children[1].textContent),
    ["goal · AWY · #22 Ari Away (scorer)", "hit · AWY · #22 Ari Away (hitter)"]);
  assert.deepEqual(page.el("markers").children.map((c) => c.getAttribute("class")), ["marker goal away latest"]);
  assert.equal(page.el("recap-note").textContent, "Goals and penalties of the selected players only.");
  assert.deepEqual(texts(page, "recap"), [
    "P1 20:00 End of P1 · AWY 0 – 1 HOM", "P2 20:00 End of P2 · AWY 0 – 1 HOM",
    "P3 10:00 Goal · AWY · #22 Ari Away · AWY 1 – 1 HOM", "P3 20:00 End of P3 · AWY 1 – 1 HOM",
    "OT 05:00 End of OT · AWY 1 – 1 HOM", "SO Shootout · AWY 1 – 2 HOM (SO)",
  ]);
});

test("the fantasy panel places each player, counting lines only up to what was watched", async () => {
  const page = await fantasyPage();
  const [teams] = requestsFor(page, "replayFantasyTeams");
  assert.deepEqual(teams.body.variables, { gameId: F.GAME_ID });
  assert.deepEqual(requestsFor(page, "replayFantasyNight")[0].body.variables, { gameId: F.GAME_ID, leagueId: TEAM.leagueId, teamId: TEAM.teamId });
  assert.equal(page.el("fantasy-team").hidden, true, "one team: no choice to make");
  const line = (g) => `G ${g} · A 0 · SOG ${g} · HIT 0 · BLK 0 · PIM 0`;
  assert.deepEqual(texts(page, "fantasy-players"), [
    `Hal Home (C) HOM · ${line(0)}`,
    "Gil Away (G) AWY · SV 0 · GA 0",
    "Abe Away (BN) Scratched · AWY",
    "Otto Other (D) Plays in another game that day",
    "Idle Ian (IR) In no imported box score that day",
    "Yahoo player 6 (BN) No NHL match",
  ]);
  assert.match(page.el("fantasy-note").textContent, /^Mine \(Pool\) on 2024-10-12\. Lines are counted/);
  assert.equal(page.el("fantasy-players").children[3].children[1].href, `?game=${OTHER_GAME}&spoilers=hidden`);
  scrubTo(page, 330);
  assert.equal(texts(page, "fantasy-players")[0], `Hal Home (C) HOM · ${line(1)}`);
  scrubTo(page, 0);
  assert.equal(texts(page, "fantasy-players")[0], `Hal Home (C) HOM · ${line(1)}`, "a watched goal stays counted");
  assert.deepEqual(page.el("home-on-ice").children.map((c) => c.className), ["goalie", "fantasy", ""]);
});

test("the fantasy filter keeps the dressed fantasy players' events", async () => {
  const page = await fantasyPage(undefined, `?game=${F.GAME_ID}`);
  const values = page.el("player-filter").children.map((o) => o.value);
  assert.deepEqual(values.slice(0, 2), ["", "fantasy"]);
  page.el("player-filter").dispatch("change", { target: { value: "fantasy" } });
  scrubTo(page, 330);
  assert.deepEqual(page.el("events").children.map((c) => c.children[1].textContent),
    ["goal · HOM · #11 Hal Home (scorer)", "faceoff · HOM · #11 Hal Home (winner), #21 Al Away (loser)"]);
});

test("an unavailable roster snapshot is said, never replaced by another day's", async () => {
  const page = await fantasyPage({ data: { replayFantasyNight: night({ roster: "unavailable", players: [] }) } });
  assert.deepEqual(texts(page, "fantasy-players"), []);
  assert.equal(page.el("fantasy-note").textContent, "No roster snapshot of Mine for 2024-10-12: another day's roster is never shown.");
  assert.deepEqual(page.el("player-filter").children.map((o) => o.value).includes("fantasy"), false);
});

test("a refused team, a missing login and no teams are each said", async () => {
  const refused = await fantasyPage({ data: { replayFantasyNight: null },
    errors: [{ message: "fantasy team is not one of your teams for this game's season", extensions: { code: "TEAM_NOT_LINKED" } }] });
  assert.equal(refused.el("fantasy-note").textContent, "Fantasy team unavailable: fantasy team is not one of your teams for this game's season");
  assert.deepEqual(texts(refused, "fantasy-players"), []);

  const anonymous = await loadedPage();
  respondTo(anonymous, "replayFantasyTeams", 0, { data: { replayFantasyTeams: null }, errors: [{ message: "authentication required" }] });
  await settle();
  assert.equal(anonymous.el("fantasy-note").textContent, "Fantasy teams unavailable: authentication required");
  assert.equal(requestsFor(anonymous, "replayFantasyNight").length, 0);

  const none = await loadedPage();
  respondTo(none, "replayFantasyTeams", 0, { data: { replayFantasyTeams: [] } });
  await settle();
  assert.equal(none.el("fantasy-note").textContent, "None of your linked fantasy teams is in this game's season.");
});

test("choosing another team drops the earlier team's late answer", async () => {
  const page = await loadedPage();
  respondTo(page, "replayFantasyTeams", 0, { data: { replayFantasyTeams: [TEAM, SECOND_TEAM] } });
  await settle();
  assert.equal(page.el("fantasy-team").hidden, false);
  page.el("fantasy-team").dispatch("change", { target: { value: "1" } });
  assert.deepEqual(requestsFor(page, "replayFantasyNight")[1].body.variables, { gameId: F.GAME_ID, leagueId: SECOND_TEAM.leagueId, teamId: SECOND_TEAM.teamId });
  respondTo(page, "replayFantasyNight", 1, { data: { replayFantasyNight: night({ team: SECOND_TEAM }) } });
  await settle();
  respondTo(page, "replayFantasyNight", 0, { data: { replayFantasyNight: night() } });
  await settle();
  assert.match(page.el("fantasy-note").textContent, /^Other \(Keeper\)/);
});

// switchGame submits another game and loads its timeline.
async function switchGame(page) {
  page.el("game-id").value = "2024020034";
  page.el("game-form").dispatch("submit");
  respondTo(page, "replayTimeline", 1, { data: { replayTimeline: F.timeline(), boxscore: F.boxscore() } });
  await settle();
}

test("a fantasy answer for an earlier game is dropped", async () => {
  const page = await loadedPage();
  page.el("game-id").value = "2024020034";
  page.el("game-form").dispatch("submit");
  respondTo(page, "replayFantasyTeams", 0, { data: { replayFantasyTeams: [TEAM] } });
  await settle();
  assert.equal(requestsFor(page, "replayFantasyNight").length, 0);
});

test("a night answer for an earlier game is dropped", async () => {
  const page = await loadedPage(`?game=${F.GAME_ID}`);
  respondTo(page, "replayFantasyTeams", 0, { data: { replayFantasyTeams: [TEAM] } });
  await settle();
  await switchGame(page);
  respondTo(page, "replayFantasyNight", 0, { data: { replayFantasyNight: night() } });
  await settle();
  assert.deepEqual(texts(page, "fantasy-players"), []);
  assert.equal(page.el("fantasy-note").textContent, "");
  assert.equal(page.el("player-filter").children.map((o) => o.value).includes("fantasy"), false);
});

test("a failed team list for the next game empties the earlier game's team choice", async () => {
  const page = await loadedPage();
  respondTo(page, "replayFantasyTeams", 0, { data: { replayFantasyTeams: [TEAM, SECOND_TEAM] } });
  await settle();
  assert.equal(page.el("fantasy-team").children.length, 2);
  await switchGame(page);
  respondTo(page, "replayFantasyTeams", 1, { data: { replayFantasyTeams: null }, errors: [{ message: "authentication required" }] });
  await settle();
  assert.deepEqual(page.el("fantasy-team").children, []);
  assert.equal(page.el("fantasy-team").hidden, true);
});

test("switching teams keeps the fantasy filter while the night loads", async () => {
  const page = await loadedPage(`?game=${F.GAME_ID}`);
  respondTo(page, "replayFantasyTeams", 0, { data: { replayFantasyTeams: [TEAM, SECOND_TEAM] } });
  await settle();
  respondTo(page, "replayFantasyNight", 0, { data: { replayFantasyNight: night() } });
  await settle();
  page.el("player-filter").dispatch("change", { target: { value: "fantasy" } });
  page.el("fantasy-team").dispatch("change", { target: { value: "1" } });
  assert.equal(page.el("player-filter").value, "fantasy", "kept while loading");
  respondTo(page, "replayFantasyNight", 1, { data: { replayFantasyNight: night({ team: SECOND_TEAM }) } });
  await settle();
  assert.equal(page.el("player-filter").value, "fantasy");
  scrubTo(page, 330);
  assert.deepEqual(page.el("events").children.map((c) => c.children[1].textContent),
    ["goal · HOM · #11 Hal Home (scorer)", "faceoff · HOM · #11 Hal Home (winner), #21 Al Away (loser)"]);
});

test("the fantasy filter falls back to all players when the next team has no dressed player", async () => {
  const page = await loadedPage(`?game=${F.GAME_ID}`);
  respondTo(page, "replayFantasyTeams", 0, { data: { replayFantasyTeams: [TEAM, SECOND_TEAM] } });
  await settle();
  respondTo(page, "replayFantasyNight", 0, { data: { replayFantasyNight: night() } });
  await settle();
  page.el("player-filter").dispatch("change", { target: { value: "fantasy" } });
  page.el("fantasy-team").dispatch("change", { target: { value: "1" } });
  respondTo(page, "replayFantasyNight", 1, { data: { replayFantasyNight: night({ team: SECOND_TEAM, roster: "unavailable", players: [] }) } });
  await settle();
  assert.equal(page.el("player-filter").value, "");
});
