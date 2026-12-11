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
    { gameSecond: 600, changeHome: 0.2 },
    { gameSecond: 3600, changeHome: -0.6 },
  ],
};

test("spoiler horizon removes future values without rescaling visible points", () => {
  const shown = S.visible(story, 600);
  assert.deepEqual(shown.points.map((point) => point.gameSecond), [0, 600]);
  assert.deepEqual(shown.turningPoints.map((point) => point.gameSecond), [600]);
  const coordinates = S.chartCoordinates(shown.points, 3600);
  assert.deepEqual(coordinates, [
    { x: 0, y: 60 },
    { x: 66.66666666666666, y: 36.00000000000001 },
  ]);
  const later = S.visible(story, 1200);
  assert.deepEqual(S.chartCoordinates(later.points, 3600), coordinates);
});

test("overtime final stays hidden until its horizon is reached", () => {
  assert.equal(S.visible(story, 3899).points.some((point) => point.terminal), false);
  assert.equal(S.visible(story, 3900).points.some((point) => point.terminal), true);
});
