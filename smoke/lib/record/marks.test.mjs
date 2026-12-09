import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { startClip } from "./marks.mjs";

test("timeLapse records ms relative to start; save writes marks.json", async () => {
  const outDir = fs.mkdtempSync(path.join(os.tmpdir(), "marks-"));
  let t = 10_000;
  const marks = startClip({ title: "C1 Switch brands" }, { outDir, now: () => t });
  t = 12_000;
  await marks.timeLapse("rollout", 4, async () => {
    t = 15_500;
  });
  const file = marks.save();
  assert.equal(file, path.join(outDir, "C1", "marks.json"));
  const json = JSON.parse(fs.readFileSync(file, "utf8"));
  assert.deepEqual(json, {
    clip: "C1",
    spans: [{ label: "rollout", realMinutes: 4, startMs: 2000, endMs: 5500 }],
  });
});

test("clip id is the title up to the first space", () => {
  const outDir = fs.mkdtempSync(path.join(os.tmpdir(), "marks-"));
  assert.equal(startClip({ title: "P-end End card" }, { outDir }).clipId, "P-end");
});
