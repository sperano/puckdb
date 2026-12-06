"use strict";
// The rink replay page: loads one game's replayTimeline (and its box score
// for names) from GraphQL and plays it back. The time logic lives in
// model.js (ReplayModel); this file only reads the DOM and renders.

const GRAPHQL_URL = "/graphql/query";
const GAME_PARAM = "game";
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
const NO_PLAY_BY_PLAY = "no_play_by_play";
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
      players { playerId role } score { home away } shotType reason highlight highlightUrl segment }
    segments { period start end home { skaters goalies } away { skaters goalies } }
    shootout { sequence playerId teamId shotType goal gameWinner }
    final { derived { home away } recorded { home away } shootout { home away } matches }
    gaps { kind period start end teamId }
    issues { kind }
    coverage { events locatableEvents locatedEvents goals goalHighlights shifts timedSeconds onIceSeconds }
  }
  boxscore(gameId: $gameId) {
    game { homeTeamAbbrev awayTeamAbbrev }
    skaters { playerId firstName lastName sweaterNumber }
    goalies { playerId firstName lastName sweaterNumber }
  }
}`;

const M = globalThis.ReplayModel;

const state = {
  timeline: null,
  names: new Map(),
  teams: { home: "Home", away: "Away" },
  t: 0,
  timer: null,
  // generation drops a response that arrives after another game was asked for.
  generation: 0,
  enabled: new Set(M.CATEGORIES.map((c) => c.key)),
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
  renderStatic();
  render();
  showReplay(true);
}

function applyBoxscore(boxscore) {
  state.names = new Map();
  state.teams = { home: "Home", away: "Away" };
  if (!boxscore) return;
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
  render();
}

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
  const events = M.visibleEvents(state.timeline, state.timeline.duration, state.enabled);
  const second = M.adjacentEvent(events, state.t, direction);
  if (second !== null) seek(second);
}

// --- Rendering ------------------------------------------------------------

function renderStatic() {
  const { game, duration } = state.timeline;
  byId("matchup").textContent = `${state.teams.away} @ ${state.teams.home}`;
  byId("game-meta").textContent = `${game.date} · ${game.state}`;
  byId("away-label").textContent = state.teams.away;
  byId("home-label").textContent = state.teams.home;
  const scrub = byId("scrub");
  scrub.max = String(duration);
  scrub.disabled = duration === 0;
  renderCoverage();
  renderGaps();
}

function render() {
  const { t, timeline } = state;
  byId("scrub").value = String(Math.floor(t));
  renderScoreboard();
  const events = M.visibleEvents(timeline, t, state.enabled);
  renderMarkers(M.markersAt(events, t, MARKER_WINDOW_SECONDS));
  renderOnIce();
  renderEvents(events);
  renderShootout();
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
  return [
    ...club.goalies.map((id) => node("li", "goalie", `${playerName(id)} (G)`)),
    ...club.skaters.map((id) => node("li", "", playerName(id))),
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

function renderCoverage() {
  const { coverage, final, issues } = state.timeline;
  const lines = [
    `${coverage.events} events, ${coverage.locatedEvents} of ${coverage.locatableEvents} locatable events with a recorded location`,
    `${coverage.goalHighlights} of ${coverage.goals} goals with a highlight clip`,
    `${coverage.onIceSeconds} of ${coverage.timedSeconds} seconds with both clubs in the shift chart`,
  ];
  if (final.derived && !final.matches) {
    lines.push(`Derived final ${scoreText(final.derived)} differs from the recorded ${scoreText(final.recorded)}`);
  }
  if (issues.length) lines.push(`${issues.length} data issues worked around`);
  byId("coverage").replaceChildren(...lines.map((line) => node("li", "", line)));
}

function renderGaps() {
  const items = state.timeline.gaps.map((gap) => node("li", "gap", gapText(gap)));
  byId("gaps").replaceChildren(...items);
}

function gapText(gap) {
  const period = state.timeline.periods.find((p) => p.number === gap.period);
  const where = `${period ? M.periodLabel(period) : `P${gap.period}`} ${M.formatClock(gap.start)}–${M.formatClock(gap.end)}`;
  if (gap.kind === NO_PLAY_BY_PLAY) return `No play by play: ${where}`;
  if (gap.kind === NO_SHIFT_CHART) return `No shift chart: ${where}`;
  if (gap.kind === CLUB_OFF_ICE) return `${teamName(gap.teamId)} off the ice in the shift chart: ${where}`;
  return `${gap.kind}: ${where}`;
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
  history.replaceState(null, "", `?${GAME_PARAM}=${gameId}`);
  loadGame(gameId);
}

const validGameId = (value) => GAME_PATTERN.test(value) && Number.isSafeInteger(Number(value));

function start() {
  renderFilters();
  byId("game-form").addEventListener("submit", submitGame);
  byId("play").addEventListener("click", togglePlayback);
  byId("previous-event").addEventListener("click", () => stepEvent(-1));
  byId("next-event").addEventListener("click", () => stepEvent(1));
  byId("scrub").addEventListener("input", (event) => {
    if (state.timeline) seek(Number(event.target.value));
  });
  const gameId = new URLSearchParams(location.search).get(GAME_PARAM);
  if (!gameId) return;
  byId("game-id").value = gameId;
  if (validGameId(gameId)) loadGame(gameId);
  else setStatus(INVALID_GAME_ID);
}

start();
