"use strict";
// Pure playback logic of the rink replay: where the playhead is, the score
// and the players on ice at that time, which events and markers show. No DOM
// and no network, so the Node tests (model_test.js) cover every time boundary.
// The browser reads it as the ReplayModel global, Node through module.exports.

(function (root) {
  const SHOOTOUT = "SO";
  const OVERTIME = "OT";
  // REGULATION_PERIODS is the last period number labelled P1..P3; overtimes
  // after it count from 1 (OT, then OT2, OT3 in the playoffs).
  const REGULATION_PERIODS = 3;
  const SECONDS_PER_MINUTE = 60;
  // Rink half-lengths in feet: recorded x is in [-100, 100], y in [-42, 42].
  const RINK_HALF_LENGTH = 100;
  const RINK_HALF_WIDTH = 42;
  const GOAL = "goal";
  const HIGHLIGHT_AVAILABLE = "available";
  const SAFE_LINK_PROTOCOLS = new Set(["https:", "http:"]);

  // CATEGORIES are the event filters, each with the feed's type keys; an
  // unlisted type falls in "other".
  const CATEGORIES = [
    { key: "goal", label: "Goals", types: ["goal"] },
    { key: "shot", label: "Shots", types: ["shot-on-goal", "missed-shot", "blocked-shot", "failed-shot-attempt"] },
    { key: "hit", label: "Hits", types: ["hit"] },
    { key: "faceoff", label: "Faceoffs", types: ["faceoff"] },
    { key: "penalty", label: "Penalties", types: ["penalty", "delayed-penalty"] },
    { key: "turnover", label: "Giveaways and takeaways", types: ["giveaway", "takeaway"] },
    { key: "other", label: "Stoppages and other", types: [] },
  ];
  const CATEGORY_OF_TYPE = new Map(CATEGORIES.flatMap((c) => c.types.map((t) => [t, c.key])));

  const eventCategory = (type) => CATEGORY_OF_TYPE.get(type) ?? "other";

  const timedPeriods = (timeline) => timeline.periods.filter((p) => p.type !== SHOOTOUT);

  const clampTime = (timeline, t) => Math.min(Math.max(t, 0), timeline.duration);

  // periodAt places game second t: the last timed period starting at or
  // before it, so a period boundary reads as the next period's 00:00, except
  // the very end, which is the last timed period's end. Null without a timed
  // period.
  function periodAt(timeline, t) {
    const periods = timedPeriods(timeline);
    if (periods.length === 0) return null;
    const second = Math.floor(clampTime(timeline, t));
    let period = periods[0];
    for (const p of periods) {
      if (p.start <= second) period = p;
    }
    return { period, clock: Math.min(second - period.start, period.end) };
  }

  // scoreAt is the score after every event at or before t, or null for a
  // game without play by play (nothing to count from).
  function scoreAt(timeline, t) {
    if (timeline.events.length === 0) return null;
    let score = { home: 0, away: 0 };
    for (const event of timeline.events) {
      if (event.gameSecond > t) break;
      score = event.score;
    }
    return score;
  }

  // segmentAt is the index of the on-ice segment covering t, [start, end)
  // within its period, or the segment ending at the period's end; -1 when the
  // shift chart covers no segment there.
  function segmentAt(timeline, t) {
    const at = periodAt(timeline, t);
    if (!at) return -1;
    const number = at.period.number;
    let ending = -1;
    for (let i = 0; i < timeline.segments.length; i++) {
      const s = timeline.segments[i];
      if (s.period !== number) continue;
      if (s.start <= at.clock && at.clock < s.end) return i;
      if (s.end === at.clock) ending = i;
    }
    return at.clock === at.period.end ? ending : -1;
  }

  // gapsAt lists the gaps covering t, bounds included.
  function gapsAt(timeline, t) {
    const at = periodAt(timeline, t);
    if (!at) return timeline.gaps.slice();
    return timeline.gaps.filter((g) => g.period === at.period.number && g.start <= at.clock && at.clock <= g.end);
  }

  const shootoutReached = (timeline, t) => timeline.shootout.length > 0 && t >= timeline.duration;

  // visibleEvents are the events of the enabled categories at or before t;
  // shootout events (at duration) show once the playhead reaches the end.
  function visibleEvents(timeline, t, enabled) {
    return timeline.events.filter((e) => e.gameSecond <= t && enabled.has(eventCategory(e.type)));
  }

  // markersAt keeps the visible events with a recorded location in the last
  // window seconds up to t: each is a marker where the event was recorded,
  // never a path between two events.
  function markersAt(events, t, window) {
    return events.filter((e) => e.location && e.gameSecond <= t && e.gameSecond >= t - window);
  }

  // adjacentEvent is the game second of the first event after the second
  // the playhead shows (floor(t), direction 1) or of the last event before t
  // (direction -1), or null. A fractional playhead (playback) shows the
  // events of its floored second, so going back from 330.4 reaches 330.
  function adjacentEvent(events, t, direction) {
    if (direction > 0) {
      const second = Math.floor(t);
      const next = events.find((e) => e.gameSecond > second);
      return next ? next.gameSecond : null;
    }
    const before = events.filter((e) => e.gameSecond < t);
    return before.length ? before[before.length - 1].gameSecond : null;
  }

  // highlightOf says what a goal's clip link is: none for an event that is
  // not a goal, the URL when the clip is available over http(s), and
  // unavailable otherwise (no clip, or a URL that is not a web link).
  function highlightOf(event) {
    if (event.type !== GOAL) return { kind: "none" };
    if (event.highlight === HIGHLIGHT_AVAILABLE && event.highlightUrl) {
      try {
        const url = new URL(event.highlightUrl);
        if (SAFE_LINK_PROTOCOLS.has(url.protocol)) return { kind: "available", url: url.href };
      } catch (_) {
        // A malformed URL is no link.
      }
    }
    return { kind: "unavailable" };
  }

  function formatClock(seconds) {
    const whole = Math.max(0, Math.floor(seconds));
    const minutes = Math.floor(whole / SECONDS_PER_MINUTE);
    return `${String(minutes).padStart(2, "0")}:${String(whole % SECONDS_PER_MINUTE).padStart(2, "0")}`;
  }

  function periodLabel(period) {
    if (period.type === SHOOTOUT) return "SO";
    if (period.type === OVERTIME) {
      const overtime = period.number - REGULATION_PERIODS;
      return overtime > 1 ? `OT${overtime}` : "OT";
    }
    return `P${period.number}`;
  }

  // rinkPoint maps a recorded location to the rink drawing's coordinates
  // (0..200 by 0..84, y pointing down).
  const rinkPoint = (location) => ({ x: location.x + RINK_HALF_LENGTH, y: RINK_HALF_WIDTH - location.y });

  const model = {
    CATEGORIES, eventCategory, periodAt, scoreAt, segmentAt, gapsAt, shootoutReached,
    visibleEvents, markersAt, adjacentEvent, highlightOf, formatClock, periodLabel, rinkPoint, clampTime,
  };
  if (typeof module !== "undefined" && module.exports) module.exports = model;
  else root.ReplayModel = model;
})(typeof globalThis !== "undefined" ? globalThis : this);
