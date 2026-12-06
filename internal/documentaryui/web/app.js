(function (root) {
  "use strict";

  const state = { story: null };
  const CATEGORY_DECIMALS = 3;
  const ABORT_ERROR = "AbortError";

  function selectedEvents(events, team, rival) {
    const ids = [team, rival].filter(Boolean).map(Number);
    return ids.length ? events.filter((event) => ids.includes(event.team_id)) : events;
  }

  function sourceLabel(source) {
    if (source.kind === "game") return `Replay game ${source.key.split(":")[1]}`;
    if (source.kind === "move") return `Move ${source.key}`;
    return source.key;
  }

  function escapeHTML(value) {
    return String(value).replace(/[&<>"']/g, (char) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[char]);
  }

  function coverageRows(coverage) {
    return [
      ["Standings", [["complete", coverage.standings_captured_dates], ["partial", coverage.standings_partial_dates], ["missing", coverage.standings_missing_dates]]],
      ["Rosters", [["complete", coverage.roster_captured_dates], ["partial", coverage.roster_partial_dates], ["missing", coverage.roster_missing_dates]]],
      ["NHL games", [["final", coverage.nhl_final_games], ["unfinished", coverage.nhl_unfinished_games]]],
      ["Transactions without dates", [["undated", coverage.undated_transactions]]],
      ["Transaction ordering", [["ambiguous", coverage.ambiguous_transactions]]]
    ];
  }

  function renderCoverage(story, target) {
    target.innerHTML = coverageRows(story.coverage).map(([label, counts]) =>
      `<article><strong>${escapeHTML(label)}</strong><span>${counts.map(([name, count]) => `${count} ${name}`).join(" · ")}</span></article>`
    ).join("");
  }

  function renderSources(sources) {
    if (!sources || !sources.length) return "";
    return `<details><summary>Source evidence</summary><ul>${sources.map((source) => {
      const label = escapeHTML(sourceLabel(source));
      return source.url ? `<li><a href="${escapeHTML(source.url)}">${label}</a></li>` : `<li><code>${label}</code></li>`;
    }).join("")}</ul></details>`;
  }

  function renderEvent(event) {
    const categories = (event.categories || []).filter((item) => item.value !== null && item.value !== undefined)
      .map((item) => `<span>${escapeHTML(item.label)} ${Number(item.value).toLocaleString(undefined, { maximumFractionDigits: CATEGORY_DECIMALS })}</span>`).join("");
    return `<li class="event ${event.kind}">
      <time>${escapeHTML(event.date)}</time><article><div class="badges"><span>${escapeHTML(event.team_name || `Team ${event.team_id}`)}</span><span>${escapeHTML(event.perspective.replaceAll("_", " "))}</span></div>
      <h3>${escapeHTML(event.title)}</h3><p>${escapeHTML(event.detail)}</p><div class="categories">${categories}</div>${renderSources(event.sources)}</article></li>`;
  }

  function render() {
    if (!state.story) return;
    const events = selectedEvents(state.story.events, byId("team").value, byId("rival").value);
    byId("timeline").innerHTML = events.map(renderEvent).join("");
    byId("count").textContent = `${events.length} event${events.length === 1 ? "" : "s"}`;
    byId("empty").hidden = events.length !== 0;
  }

  function options(teams, first) {
    return first + teams.map((team) => `<option value="${team.id}">${escapeHTML(team.name)}${team.linked ? " · yours" : ""}</option>`).join("");
  }

  async function fetchStory(leagueID, signal) {
    const response = await fetch(`api/story?league=${encodeURIComponent(leagueID)}`, { signal });
    if (!response.ok) throw new Error((await response.json()).error);
    return response.json();
  }

  function applyStory(story) {
    state.story = story;
    byId("subtitle").textContent = `${state.story.league.name} · ${state.story.from} through ${state.story.through}`;
    byId("team").innerHTML = options(state.story.teams, '<option value="">All teams</option>');
    byId("rival").innerHTML = options(state.story.teams, '<option value="">No rival</option>');
    const linked = state.story.teams.find((team) => team.linked);
    if (linked) byId("team").value = linked.id;
    const unsupported = state.story.turning_points_state === "unsupported";
    byId("notice").hidden = !unsupported;
    byId("notice").textContent = unsupported ? `Turning points unavailable: ${state.story.turning_points_note}` : "";
    renderCoverage(state.story, byId("coverage"));
    render();
  }

  function latestOnly(load, apply) {
    let generation = 0;
    let controller;
    return async (...args) => {
      const current = ++generation;
      if (controller) controller.abort();
      controller = new AbortController();
      try {
        const value = await load(...args, controller.signal);
        if (current === generation) apply(value);
      } catch (error) {
        if (error.name === ABORT_ERROR) return;
        if (current === generation) throw error;
      }
    };
  }

  const loadStory = latestOnly(fetchStory, applyStory);

  function showError(error) {
    byId("notice").hidden = false;
    byId("notice").textContent = error.message;
  }

  async function start() {
    try {
      const response = await fetch("api/leagues");
      if (!response.ok) throw new Error((await response.json()).error);
      const leagues = await response.json();
      byId("league").innerHTML = leagues.map((league) => `<option value="${league.id}">${escapeHTML(league.name)} · ${league.season}</option>`).join("");
      if (!leagues.length) throw new Error("No linked fantasy leagues are available.");
      await loadStory(leagues[0].id);
    } catch (error) {
      showError(error);
    }
  }

  function byId(id) { return document.getElementById(id); }

  if (typeof module !== "undefined") module.exports = { selectedEvents, sourceLabel, coverageRows, escapeHTML, latestOnly };
  if (root.document) {
    root.addEventListener("DOMContentLoaded", start);
    root.addEventListener("change", (event) => {
      if (event.target.id === "league") loadStory(event.target.value).catch(showError);
      if (event.target.id === "team" || event.target.id === "rival") render();
    });
  }
})(typeof window === "undefined" ? globalThis : window);
