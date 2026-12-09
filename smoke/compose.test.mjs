import test from "node:test";
import assert from "node:assert/strict";
import { segments, ffmpegArgs } from "./compose.mjs";

test("no spans is one normal segment", () => {
  assert.deepEqual(segments(60000, [], 20), [{ fromMs: 0, toMs: 60000, speed: 1 }]);
});

test("a span becomes a sped-up, badged middle segment", () => {
  const s = segments(60000, [{ startMs: 10000, endMs: 40000, realMinutes: 18 }], 20);
  assert.equal(s.length, 3);
  assert.deepEqual(s[0], { fromMs: 0, toMs: 10000, speed: 1 });
  assert.deepEqual(s[1], { fromMs: 10000, toMs: 40000, speed: 20, badge: "≈ 18 min" });
  assert.deepEqual(s[2], { fromMs: 40000, toMs: 60000, speed: 1 });
});

test("spans are sorted and a span past the end is clamped", () => {
  const s = segments(
    60000,
    [
      { startMs: 50000, endMs: 90000, realMinutes: 5 },
      { startMs: 10000, endMs: 20000, realMinutes: 2 },
    ],
    20,
  );
  assert.deepEqual(
    s.map((x) => [x.fromMs, x.toMs, x.speed]),
    [[0, 10000, 1], [10000, 20000, 20], [20000, 50000, 1], [50000, 60000, 20]],
  );
  assert.equal(s[0].fromMs, 0);
  assert.equal(s.at(-1).toMs, 60000);
});

test("ffmpegArgs concatenates every part once and writes out/cuts/<name>.mp4", () => {
  const cut = { name: "demo", clips: ["A", "B"], speed: 20 };
  const clips = {
    A: { video: "/r/A/video.webm", durationMs: 3000, spans: [] },
    B: { video: "/r/B/video.webm", durationMs: 3000, spans: [{ startMs: 1000, endMs: 2000, realMinutes: 4 }] },
  };
  const args = ffmpegArgs(cut, clips);
  const graph = args[args.indexOf("-filter_complex") + 1];
  assert.equal(graph.match(/concat=n=/g).length, 1);
  assert.match(graph, /concat=n=4:v=1:a=0/);
  assert.match(graph, /scale=1440:900,fps=30/);
  assert.equal(args.filter((a) => a === "-i").length, 2);
  assert.ok(args.at(-1).endsWith("out/cuts/demo.mp4"));
  assert.ok(args.includes("yuv420p"));
});

test("ffmpegArgs adds a badge drawtext only when asked", () => {
  const cut = { name: "d", clips: ["B"], speed: 20 };
  const clips = { B: { video: "v.webm", durationMs: 3000, spans: [{ startMs: 1000, endMs: 2000, realMinutes: 4 }] } };
  const plain = ffmpegArgs(cut, clips).join(" ");
  assert.doesNotMatch(plain, /drawtext/);
  const withText = ffmpegArgs(cut, clips, { badge: "drawtext" }).join(" ");
  assert.match(withText, /drawtext=text='≈ 4 min'/);
});

test("overlay badge adds a looped png input and overlays it on the span segment only", () => {
  const cut = { name: "d", clips: ["B"], speed: 20 };
  const clips = { B: { video: "v.webm", durationMs: 3000, spans: [{ startMs: 1000, endMs: 2000, realMinutes: 4 }] } };
  const args = ffmpegArgs(cut, clips, { badge: "overlay", badgeImages: { "≈ 4 min": "/t/b4.png" } });
  const s = args.join(" ");
  assert.match(s, /-loop 1 -framerate 30 -i \/t\/b4\.png/);
  assert.equal(args.filter((a) => a === "-i").length, 2);
  const graph = args[args.indexOf("-filter_complex") + 1];
  assert.equal(graph.match(/overlay=/g).length, 1);
  // clip is input 0, the badge png input 1; only the sped-up segment is overlaid
  assert.match(graph, /\[0:v\]trim=start=1\.000:end=2\.000[^;]*\[s\d+\];\[s\d+\]\[1:v\]overlay=W-w-24:24:shortest=1\[v\d+\]/);
  assert.doesNotMatch(s, /drawtext/);
});
