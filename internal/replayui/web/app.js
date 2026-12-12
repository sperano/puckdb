"use strict";
// The rink replay page: loads one game's replayTimeline, gameStory and box
// score from GraphQL and plays them back. The time logic lives in
// model.js (ReplayModel) and the spoiler-free horizon and recap logic in
// recap.js (ReplayRecap); the recap and fantasy panels render in panels.js.
// story.js renders calibrated win probability. This file owns the state,
// reads the DOM and renders the rest.

const GRAPHQL_URL = "/graphql/query";
const GAME_PARAM = "game";
// SPOILER_PARAM=SPOILERS_HIDDEN in the URL opens the page spoiler-free.
const SPOILER_PARAM = "spoilers";
const SPOILERS_HIDDEN = "hidden";
// Player filter values besides a player ID.
const ALL_PLAYERS = "";
const FANTASY_PLAYERS = "fantasy";
const GAME_PATTERN = /^[1-9][0-9]*$/;
const INVALID_GAME_ID = "Enter a positive NHL game ID, such as 2024020033.";
// TICK_MS is the playback timer's period; each tick advances speed × TICK_MS
// of game time.
const TICK_MS = 250;
const MS_PER_SECOND = 1000;
// MARKER_WINDOW_SECONDS is how long (game seconds) an event's marker stays
// on the rink after it happened.
const MARKER_WINDOW_SECONDS = 60;
const MARKER_RADIUS = 2;
const LATEST_MARKER_RADIUS = 3.5;
// EVENT_LIST_LIMIT caps the event list (most recent first).
const EVENT_LIST_LIMIT = 30;
const SVG_NS = "http://www.w3.org/2000/svg";
const REPLAY_FIELD = "replayTimeline";
const NO_SHIFT_CHART = "no_shift_chart";
const CLUB_OFF_ICE = "club_off_ice";
const SHOOTOUT_ON_ICE = "Shootout: the shift chart has no on-ice players.";
// UNLOCATED_CATEGORIES are the filters whose events carry no coordinate, so
// a missing one is not worth flagging.
const UNLOCATED_CATEGORIES = new Set(["other"]);

const REPLAY_QUERY = `query Replay($gameId: Int64!) {
  replayTimeline(gameId: $gameId) {
    game { id date state gameType homeTeamId awayTeamId homeScore awayScore }
    periods { number type start end length shiftChart }
    duration
    events { seq eventId period periodType clock gameSecond type teamId location { x y zone }
      players { playerId role } score { home away } shotType penalty { descKey minutes } reason highlight highlightUrl segment }
    segments { period start end home { skaters goalies } away { skaters goalies } }
    shootout { sequence playerId teamId shotType goal gameWinner }
    final { derived { home away } recorded { home away } shootout { home away } matches }
    gaps { kind period start end teamId }
    issues { kind }
    coverage { events locatableEvents locatedEvents goals goalHighlights shifts timedSeconds onIceSeconds }
  }
  gameStory(gameId: $gameId) {
    modelVersion modelHash
    points { seq eventId gameSecond period eventType score { home away } homeProbability terminal }
    turningPoints { seq eventId gameSecond period eventType teamId score { home away } beforeHome afterHome changeHome xg { expectedGoal goal teamId } }
    xg { available modelVersion modelHash truncated }
  }
  boxscore(gameId: $gameId) {
    game { homeTeamAbbrev awayTeamAbbrev }
    skaters { playerId firstName lastName sweaterNumber }
    goalies { playerId firstName lastName sweaterNumber }
  }
}`;

const M = globalThis.ReplayModel;
const R = globalThis.ReplayRecap;
const state = {
  timeline: null,
  names: new Map(),
  teams: { home: "Home", away: "Away" },
  t: 0,
  timer: null,
  // generation drops a response that arrives after another game was asked for.
  generation: 0,
  enabled: new Set(M.CATEGORIES.map((c) => c.key)),
  goalies: new Set(),
  // Spoiler-free: nothing past the furthest second seen is shown until
  // revealed (see recap.js).
  spoilerFree: false,
  revealed: false,
  seen: 0,
  // player is the player filter: ALL_PLAYERS, FANTASY_PLAYERS or an ID.
  player: ALL_PLAYERS,
};
const byId = (id) => document.getElementById(id);
const node = (tag, className, text) => {
  const result = document.createElement(tag);
  if (className) result.className = className;
  if (text !== undefined) result.textContent = text;
  return result;
};

async function graphql(query, variables) {
  const response = await fetch(GRAPHQL_URL, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ query, variables }),
  });
  if (!response.ok) throw new Error(`HTTP ${response.status}`);
  return response.json();
}

const setStatus = (text) => { byId("status").textContent = text; };
function showReplay(visible) {
  byId("replay").hidden = !visible;
}
// replayError is the message of an error on the replayTimeline field (or of
// the whole request), ignoring the box score's, which only costs the names.
function replayError(errors) {
  const error = (errors ?? []).find((e) => !e.path || e.path[0] === REPLAY_FIELD);
  return error ? error.message : "";
}
async function loadGame(gameId) {
  const generation = ++state.generation;
  stopPlayback();
  setStatus(`Loading game ${gameId}…`);
  let result;
  try {
    result = await graphql(REPLAY_QUERY, { gameId: Number(gameId) });
  } catch (error) {
    if (generation !== state.generation) return;
    stopPlayback();
    showReplay(false);
    setStatus(`Could not load game ${gameId}: ${error.message}`);
    return;
  }
  if (generation !== state.generation) return;
  // Play pressed while the request ran started a timer on the previous game.
  stopPlayback();
  const timeline = result.data?.[REPLAY_FIELD];
  if (!timeline) {
    const message = replayError(result.errors);
    showReplay(false);
    setStatus(message ? `Could not load game ${gameId}: ${message}` : `Game ${gameId} not found.`);
    return;
  }
  applyBoxscore(result.data.boxscore);
  setStatus(result.data.boxscore ? "" : "Player names unavailable: showing player IDs.");
  state.timeline = timeline;
  state.t = 0;
  state.seen = 0;
  state.revealed = false;
  state.player = ALL_PLAYERS;
  storyPanel.load(result.data.gameStory ?? null);
  // load resets the previous game's panels before its first await.
  const fantasy = panels.load(Number(gameId), generation);
  renderStatic();
  render();
  showReplay(true);
  await fantasy;
}

function applyBoxscore(boxscore) {
  state.names = new Map();
  state.teams = { home: "Home", away: "Away" };
  state.goalies = new Set();
  state.roster = [];
  if (!boxscore) return;
  state.goalies = new Set(boxscore.goalies.map((p) => p.playerId));
  state.roster = [...boxscore.skaters, ...boxscore.goalies];
  state.teams = { home: boxscore.game.homeTeamAbbrev, away: boxscore.game.awayTeamAbbrev };
  for (const p of [...boxscore.skaters, ...boxscore.goalies]) {
    state.names.set(p.playerId, `#${p.sweaterNumber} ${p.firstName} ${p.lastName}`);
  }
}

const playerName = (id) => state.names.get(id) ?? `Player ${id}`;

function teamName(teamId) {
  const game = state.timeline.game;
  if (teamId === game.homeTeamId) return state.teams.home;
  if (teamId === game.awayTeamId) return state.teams.away;
  return "";
}

const scoreText = (score) => `${state.teams.away} ${score.away} – ${score.home} ${state.teams.home}`;

// --- Playback -------------------------------------------------------------

function seek(t) {
  state.t = M.clampTime(state.timeline, t);
  state.seen = Math.max(state.seen, state.t);
  render();
}

// limit is the horizon: how far the page may show (recap.js).
const limit = () => R.horizon(state.timeline, state.spoilerFree, state.revealed, state.seen);
const spoilersHidden = () => state.spoilerFree && !state.revealed;

// playerSet is the player filter as a Set of player IDs, or null for all.
function playerSet() {
  if (state.player === ALL_PLAYERS) return null;
  if (state.player === FANTASY_PLAYERS) return panels.fantasyPlayerIds() ?? new Set();
  return new Set([Number(state.player)]);
}

// filteredEvents are the events of the enabled categories and players up
// to t.
const filteredEvents = (t) => M.visibleEvents(state.timeline, t, state.enabled).filter((e) => R.involves(e, playerSet()));

function stopPlayback() {
  if (state.timer !== null) clearInterval(state.timer);
  state.timer = null;
  byId("play").textContent = "Play";
}

function tick() {
  const speed = Number(byId("speed").value);
  seek(state.t + (speed * TICK_MS) / MS_PER_SECOND);
  if (state.t >= state.timeline.duration) stopPlayback();
}

function togglePlayback() {
  if (!state.timeline) return;
  if (state.timer !== null) {
    stopPlayback();
    return;
  }
  if (state.t >= state.timeline.duration) seek(0);
  state.timer = setInterval(tick, TICK_MS);
  byId("play").textContent = "Pause";
}

function stepEvent(direction) {
  if (!state.timeline) return;
  // A spoiler-free step forward ignores the filters (recap.js nextEvent).
  const second = direction > 0 && spoilersHidden()
    ? R.nextEvent(state.timeline, state.t)
    : M.adjacentEvent(filteredEvents(state.timeline.duration), state.t, direction);
  if (second !== null) seek(second);
}

// --- Rendering ------------------------------------------------------------

function renderStatic() {
  const { game, duration } = state.timeline;
  byId("matchup").textContent = `${state.teams.away} @ ${state.teams.home}`;
  byId("game-meta").textContent = `${game.date} · ${game.state}`;
  byId("away-label").textContent = state.teams.away;
  byId("home-label").textContent = state.teams.home;
  byId("scrub").disabled = duration === 0;
  renderPlayerFilter();
}

function render() {
  const { t, timeline } = state;
  const scrub = byId("scrub");
  scrub.max = String(R.scrubLimit(timeline, state.spoilerFree, state.revealed, state.seen));
  scrub.value = String(Math.floor(t));
  renderScoreboard();
  const events = filteredEvents(t);
  renderMarkers(M.markersAt(events, t, MARKER_WINDOW_SECONDS));
  renderOnIce();
  renderEvents(events);
  renderShootout();
  panels.render(limit(), playerSet());
  storyPanel.render(limit(), R.scrubLimit(timeline, state.spoilerFree, state.revealed, state.seen));
  byId("reveal").hidden = !spoilersHidden();
}

function renderScoreboard() {
  const { t, timeline } = state;
  const at = M.periodAt(timeline, t);
  if (M.shootoutReached(timeline, t)) {
    byId("clock").textContent = "SO";
    byId("score").textContent = timeline.final.derived ? `${scoreText(timeline.final.derived)} (SO)` : "Score unknown";
    return;
  }
  byId("clock").textContent = at ? `${M.periodLabel(at.period)} ${M.formatClock(at.clock)}` : "No timed periods";
  const score = M.scoreAt(timeline, t);
  byId("score").textContent = score ? scoreText(score) : "Score unknown (no play by play)";
}

function renderMarkers(markers) {
  const group = byId("markers");
  const latest = markers.length ? markers[markers.length - 1] : null;
  group.replaceChildren(...markers.map((event) => markerFor(event, event === latest)));
}

function markerFor(event, latest) {
  const point = M.rinkPoint(event.location);
  const circle = document.createElementNS(SVG_NS, "circle");
  const side = event.teamId === state.timeline.game.homeTeamId ? "home" : "away";
  circle.setAttribute("class", `marker ${M.eventCategory(event.type)} ${side}${latest ? " latest" : ""}`);
  circle.setAttribute("cx", String(point.x));
  circle.setAttribute("cy", String(point.y));
  circle.setAttribute("r", String(latest ? LATEST_MARKER_RADIUS : MARKER_RADIUS));
  const title = document.createElementNS(SVG_NS, "title");
  title.textContent = eventSummary(event);
  circle.append(title);
  return circle;
}

function renderOnIce() {
  const { t, timeline } = state;
  const shootout = M.shootoutReached(timeline, t);
  const index = shootout ? -1 : M.segmentAt(timeline, t);
  const segment = index >= 0 ? timeline.segments[index] : null;
  byId("away-on-ice").replaceChildren(...onIceItems(segment?.away));
  byId("home-on-ice").replaceChildren(...onIceItems(segment?.home));
  byId("on-ice-note").textContent = shootout ? SHOOTOUT_ON_ICE : onIceNote(M.gapsAt(timeline, t), segment);
}

function onIceItems(club) {
  if (!club) return [];
  const fantasy = panels.fantasyPlayerIds() ?? new Set();
  const mark = (id, className) => [className, fantasy.has(id) ? "fantasy" : ""].filter(Boolean).join(" ");
  return [
    ...club.goalies.map((id) => node("li", mark(id, "goalie"), `${playerName(id)} (G)`)),
    ...club.skaters.map((id) => node("li", mark(id, ""), playerName(id))),
  ];
}

function onIceNote(gaps, segment) {
  if (gaps.some((g) => g.kind === NO_SHIFT_CHART)) return "No shift chart for this period.";
  const offIce = gaps.filter((g) => g.kind === CLUB_OFF_ICE).map((g) => teamName(g.teamId));
  if (offIce.length) return `Nobody on the ice in the shift chart for ${offIce.join(" and ")}.`;
  return segment ? "" : "No on-ice data at this time.";
}

function renderEvents(events) {
  const recent = events.slice(-EVENT_LIST_LIMIT).reverse();
  byId("events").replaceChildren(...recent.map(eventItem));
}

function eventItem(event) {
  const item = node("li", `event ${M.eventCategory(event.type)}`);
  const time = node("button", "seek", eventTime(event));
  time.type = "button";
  time.addEventListener("click", () => seek(event.gameSecond));
  item.append(time, node("span", "summary", eventSummary(event)));
  if (event.type === "goal") item.append(node("span", "goal-score", scoreText(event.score)));
  item.append(...highlightNodes(event));
  if (!event.location && !UNLOCATED_CATEGORIES.has(M.eventCategory(event.type))) {
    item.append(node("span", "tag", "no recorded location"));
  }
  return item;
}

function eventTime(event) {
  const period = state.timeline.periods.find((p) => p.number === event.period);
  const label = period ? M.periodLabel(period) : `P${event.period}`;
  return event.periodType === "SO" ? label : `${label} ${M.formatClock(event.clock)}`;
}

function eventSummary(event) {
  const team = teamName(event.teamId);
  const players = event.players.map((p) => `${playerName(p.playerId)} (${p.role})`).join(", ");
  return [event.type, team, players].filter(Boolean).join(" · ");
}

function highlightNodes(event) {
  const highlight = M.highlightOf(event);
  if (highlight.kind === "none") return [];
  if (highlight.kind === "unavailable") return [node("span", "tag", "No highlight clip")];
  const link = node("a", "highlight", "Highlight");
  link.href = highlight.url;
  link.target = "_blank";
  link.rel = "noopener noreferrer";
  return [link];
}

function renderShootout() {
  const { t, timeline } = state;
  const reached = M.shootoutReached(timeline, t);
  byId("shootout-panel").hidden = !reached;
  if (!reached) return;
  byId("shootout").replaceChildren(...timeline.shootout.map((a) => {
    const result = a.goal ? (a.gameWinner ? "goal, winner" : "goal") : "no goal";
    return node("li", a.goal ? "goal" : "", `${teamName(a.teamId)} · ${playerName(a.playerId)} · ${result}`);
  }));
}

// --- Wiring ---------------------------------------------------------------

function renderFilters() {
  const fieldset = byId("filters");
  for (const category of M.CATEGORIES) {
    const label = node("label", "filter");
    const box = node("input");
    box.type = "checkbox";
    box.checked = true;
    box.dataset.category = category.key;
    box.addEventListener("change", () => toggleCategory(category.key, box.checked));
    label.append(box, node("span", "", category.label));
    fieldset.append(label);
  }
}

function toggleCategory(key, enabled) {
  if (enabled) state.enabled.add(key);
  else state.enabled.delete(key);
  if (state.timeline) render();
}

function submitGame(event) {
  event.preventDefault();
  const gameId = byId("game-id").value.trim();
  if (!validGameId(gameId)) {
    setStatus(INVALID_GAME_ID);
    return;
  }
  history.replaceState(null, "", gameLink(gameId));
  loadGame(gameId);
}

// gameLink is the page's URL for a game, keeping spoiler-free mode.
function gameLink(gameId) {
  return `?${GAME_PARAM}=${gameId}${state.spoilerFree ? `&${SPOILER_PARAM}=${SPOILERS_HIDDEN}` : ""}`;
}

// setSpoilerFree turns spoiler-free mode on (the horizon starts at the
// playhead) or off (everything shows).
function setSpoilerFree(on) {
  state.spoilerFree = on;
  state.revealed = false;
  state.seen = state.t;
  const gameId = byId("game-id").value.trim();
  if (validGameId(gameId)) history.replaceState(null, "", gameLink(gameId));
  if (state.timeline) render();
}

function reveal() {
  state.revealed = true;
  if (state.timeline) render();
}

// renderPlayerFilter lists every player, plus the fantasy team's when a
// loaded night has a player dressed in the game, or while a team's night is
// loading (so a team switch keeps that choice); a choice no longer listed
// falls back to all players.
function renderPlayerFilter() {
  const select = byId("player-filter");
  const option = (value, text) => {
    const o = node("option", "", text);
    o.value = value;
    return o;
  };
  const options = [option(ALL_PLAYERS, "All players")];
  if (panels.fantasyPlayerIds()?.size || panels.nightPending()) options.push(option(FANTASY_PLAYERS, "My fantasy team"));
  for (const p of state.roster ?? []) {
    options.push(option(String(p.playerId), `${teamName(R.playerClub(state.timeline, p.playerId))} ${playerName(p.playerId)}`.trim()));
  }
  select.replaceChildren(...options);
  if (!options.some((o) => o.value === state.player)) state.player = ALL_PLAYERS;
  select.value = state.player;
}

function choosePlayer(value) {
  state.player = value;
  if (state.timeline) render();
}

function timeText(t) {
  const at = M.periodAt(state.timeline, t);
  return at ? `${M.periodLabel(at.period)} ${M.formatClock(at.clock)}` : "";
}

const panels = globalThis.ReplayPanels.create({
  byId, node, graphql, playerName, teamName, scoreText, eventTime, seek, gameLink, timeText,
  timeline: () => state.timeline,
  generation: () => state.generation,
  isGoalie: (id) => state.goalies.has(id),
  onChange: () => {
    if (!state.timeline) return;
    renderPlayerFilter();
    render();
  },
});

const storyPanel = globalThis.ReplayStory.create({ byId, node, teamName, scoreText, seek });

const validGameId = (value) => GAME_PATTERN.test(value) && Number.isSafeInteger(Number(value));

function start() {
  renderFilters();
  const params = new URLSearchParams(location.search);
  state.spoilerFree = params.get(SPOILER_PARAM) === SPOILERS_HIDDEN;
  byId("spoiler-free").checked = state.spoilerFree;
  byId("spoiler-free").addEventListener("change", (event) => setSpoilerFree(event.target.checked));
  byId("reveal").addEventListener("click", reveal);
  byId("player-filter").addEventListener("change", (event) => choosePlayer(event.target.value));
  byId("fantasy-team").addEventListener("change", (event) => {
    if (state.timeline) panels.chooseTeam(state.timeline.game.id, Number(event.target.value));
  });
  byId("game-form").addEventListener("submit", submitGame);
  byId("play").addEventListener("click", togglePlayback);
  byId("previous-event").addEventListener("click", () => stepEvent(-1));
  byId("next-event").addEventListener("click", () => stepEvent(1));
  byId("scrub").addEventListener("input", (event) => {
    if (state.timeline) seek(Number(event.target.value));
  });
  const gameId = params.get(GAME_PARAM);
  if (!gameId) return;
  byId("game-id").value = gameId;
  if (validGameId(gameId)) loadGame(gameId);
  else setStatus(INVALID_GAME_ID);
}

start();
