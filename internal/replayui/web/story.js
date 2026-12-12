"use strict";
// Rendering and spoiler boundaries for calibrated win probability. The client
// filters the curve and turning-point candidates to the visible horizon,
// then ranks only the visible turning points.
(function (root) {
  const SVG_NS = "http://www.w3.org/2000/svg";
  const CHART_WIDTH = 400;
  const CHART_HEIGHT = 120;
  const PERCENT = 100;
  const TURNING_POINT_MAX = 5;

  function strongest(points) {
    return points.toSorted((a, b) => Math.abs(b.changeHome) - Math.abs(a.changeHome) || a.seq - b.seq)
      .slice(0, TURNING_POINT_MAX)
      .toSorted((a, b) => a.seq - b.seq);
  }

  function visible(story, horizon) {
    if (!story) return { points: [], turningPoints: [] };
    return {
      points: story.points.filter((point) => point.gameSecond <= horizon),
      turningPoints: strongest(story.turningPoints.filter((point) => point.gameSecond <= horizon)),
    };
  }

  function chartCoordinates(points, horizon) {
    const span = Math.max(1, horizon);
    return points.map((point) => ({
      x: (point.gameSecond / span) * CHART_WIDTH,
      y: (1 - point.homeProbability) * CHART_HEIGHT,
    }));
  }

  function create(deps) {
    let story = null;

    function load(value) {
      story = value;
      deps.byId("story-panel").hidden = !value;
    }

    function render(horizon, span) {
      if (!story) return;
      const shown = visible(story, horizon);
      renderChart(shown.points, span);
      deps.byId("turning-points").replaceChildren(...shown.turningPoints.map(turningItem));
      deps.byId("story-note").textContent = story.xg.available
        ? `Calibrated win probability. xG (${story.xg.modelVersion}) is shot-quality evidence, not win probability.${story.xg.truncated ? " xG evidence is truncated." : ""}`
        : "Calibrated win probability. Published xG evidence is unavailable for this game.";
    }

    function renderChart(points, span) {
      const chart = deps.byId("story-chart");
      const line = document.createElementNS(SVG_NS, "polyline");
      line.setAttribute("class", "probability-line");
      line.setAttribute("fill", "none");
      line.setAttribute("points", chartCoordinates(points, span)
        .map((point) => `${point.x},${point.y}`).join(" "));
      chart.replaceChildren(line);
    }

    function turningItem(point) {
      const direction = point.changeHome >= 0 ? "rose" : "fell";
      const item = deps.node("li", "turning-point");
      const button = deps.node("button", "seek", `${point.eventType} · ${deps.teamName(point.teamId)}`);
      button.type = "button";
      button.addEventListener("click", () => deps.seek(point.gameSecond));
      const change = Math.abs(point.changeHome * PERCENT).toFixed(1);
      const evidence = point.xg ? ` · xG ${(point.xg.expectedGoal * PERCENT).toFixed(1)}%` : "";
      item.append(button, deps.node("span", "summary",
        `Home chance ${direction} ${change} points · ${deps.scoreText(point.score)}${evidence}`));
      return item;
    }

    return { load, render };
  }

  const storyModel = { visible, chartCoordinates, create };
  if (typeof module !== "undefined" && module.exports) module.exports = storyModel;
  else root.ReplayStory = storyModel;
}(typeof globalThis !== "undefined" ? globalThis : this));
