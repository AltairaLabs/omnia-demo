import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const defaultOutDir = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../../../out/record");

export function clipId(title) {
  return title.split(" ")[0];
}

// Spans the composer later time-lapses: real minutes the action takes live,
// positioned in ms from the start of the clip's video.
export function startClip(testInfo, { outDir = defaultOutDir, now = Date.now } = {}) {
  const id = clipId(testInfo.title);
  const t0 = now();
  const spans = [];
  return {
    clipId: id,
    dir: path.join(outDir, id),
    async timeLapse(label, realMinutes, fn) {
      const startMs = now() - t0;
      await fn();
      spans.push({ label, realMinutes, startMs, endMs: now() - t0 });
    },
    save() {
      const dir = path.join(outDir, id);
      fs.mkdirSync(dir, { recursive: true });
      const file = path.join(dir, "marks.json");
      fs.writeFileSync(file, JSON.stringify({ clip: id, spans }, null, 2) + "\n");
      return file;
    },
  };
}
