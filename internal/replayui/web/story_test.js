"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const S = require("./story.js");

const story = {
  points: [
    { gameSecond: 0, homeProbability: 0.5 },
    { gameSecond: 600, homeProbability: 0.7 },
    { gameSecond: 3600, homeProbability: 0.1 },
    { gameSecond: 3900, homeProbability: 1, terminal: true },
  ],
  turningPoints: [
    { seq: 0, gameSecond: 300, changeHome: 0.04 },
    { seq: 1, gameSecond: 600, changeHome: 0.2 },
    { seq: 2, gameSecond: 1800, changeHome: 0.3 },
    { seq: 3, gameSecond: 2100, changeHome: -0.4 },
    { seq: 4, gameSecond: 2400, changeHome: 0.5 },
    { seq: 5, gameSecond: 3000, changeHome: -0.6 },
    { seq: 6, gameSecond: 3600, changeHome: 0.7 },
  ],
};

test("spoiler horizon removes future values without rescaling visible points", () => {
  const shown = S.visible(story, 600);
  assert.deepEqual(shown.points.map((point) => point.gameSecond), [0, 600]);
  assert.deepEqual(shown.turningPoints.map((point) => point.gameSecond), [300, 600]);
  const coordinates = S.chartCoordinates(shown.points, 3600);
  assert.deepEqual(coordinates, [
    { x: 0, y: 60 },
    { x: 66.66666666666666, y: 36.00000000000001 },
  ]);
  const later = S.visible(story, 1200);
  assert.deepEqual(S.chartCoordinates(later.points, 3600), coordinates);
});

test("turning points are ranked after the spoiler horizon is applied", () => {
  assert.deepEqual(S.visible(story, 600).turningPoints.map((point) => point.seq), [0, 1]);
  assert.deepEqual(S.visible(story, 3600).turningPoints.map((point) => point.seq), [2, 3, 4, 5, 6]);
});

test("equal-strength turning points prefer earlier sequences across the cutoff", () => {
  const lastCandidateSeq = 5;
  const turningPoints = [5, 4, 3, 2, 1, 0].map((seq) => ({
    seq,
    gameSecond: seq,
    changeHome: seq % 2 ? -0.2 : 0.2,
  }));
  const shown = S.visible({ points: [], turningPoints }, lastCandidateSeq);
  assert.deepEqual(shown.turningPoints.map((point) => point.seq), [0, 1, 2, 3, 4]);
});

test("overtime final stays hidden until its horizon is reached", () => {
  assert.equal(S.visible(story, 3899).points.some((point) => point.terminal), false);
  assert.equal(S.visible(story, 3900).points.some((point) => point.terminal), true);
});
