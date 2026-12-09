// Cut composer: renders a manifest of recorded clips into one mp4, with each
// marked long-wait span sped up and badged "≈ N min".
//
//   node smoke/compose.mjs smoke/cuts/operator-15.yaml
//
// Reads out/record/<id>/{video.webm,marks.json}, writes out/cuts/<name>.mp4.
// Env overrides: RECORD_DIR (clip input dir), CUTS_OUT (output dir).
// The manifest is read with `yq -o=json`; ffmpeg/ffprobe must be on PATH.
// The badge is drawn with ffmpeg's drawtext when built in; otherwise a PNG pill
// is rendered with rsvg-convert and overlaid. With neither, the speed-up still
// happens but the badge is omitted (a warning is printed).
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { execFileSync, spawnSync } from "node:child_process";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");

// Split 0..durationMs into contiguous segments; each span is one sped-up
// segment, the gaps are speed 1.
export function segments(durationMs, spans, speed) {
  const out = [];
  let at = 0;
  const sorted = [...spans].sort((a, b) => a.startMs - b.startMs);
  for (const sp of sorted) {
    const from = Math.max(sp.startMs, at);
    const to = Math.min(sp.endMs, durationMs);
    if (to <= from) continue;
    if (from > at) out.push({ fromMs: at, toMs: from, speed: 1 });
    out.push({ fromMs: from, toMs: to, speed, badge: `≈ ${sp.realMinutes} min` });
    at = to;
  }
  if (at < durationMs) out.push({ fromMs: at, toMs: durationMs, speed: 1 });
  return out;
}

const sec = (ms) => (ms / 1000).toFixed(3);

// clips: { [id]: { video, durationMs, spans } }. One ffmpeg invocation.
// badge: "drawtext" (ffmpeg text filter), "overlay" (a PNG per badge text, from
// badgeImages { text: pngPath }, looped as an extra input) or "none".
export function ffmpegArgs(cut, clips, { badge = "none", badgeImages = {}, outDir = path.join(root, "out/cuts") } = {}) {
  const inputs = [];
  const badgeInputs = [];
  const chains = [];
  const labels = [];
  cut.clips.forEach((id, i) => {
    const c = clips[id];
    inputs.push("-i", c.video);
    for (const seg of segments(c.durationMs, c.spans, cut.speed)) {
      const n = labels.length;
      const label = `v${n}`;
      const f = `[${i}:v]trim=start=${sec(seg.fromMs)}:end=${sec(seg.toMs)},setpts=(PTS-STARTPTS)/${seg.speed},scale=1440:900,fps=30`;
      if (seg.badge && badge === "drawtext") {
        chains.push(`${f},drawtext=text='${seg.badge}':fontcolor=white:fontsize=36:box=1:boxcolor=black@0.6:boxborderw=12:x=w-tw-40:y=40[${label}]`);
      } else if (seg.badge && badge === "overlay") {
        // an input feeds one filter, so each badged segment gets its own looped PNG
        const idx = cut.clips.length + badgeInputs.length / 6;
        badgeInputs.push("-loop", "1", "-framerate", "30", "-i", badgeImages[seg.badge]);
        chains.push(`${f}[s${n}];[s${n}][${idx}:v]overlay=W-w-24:24:shortest=1[${label}]`);
      } else {
        chains.push(`${f}[${label}]`);
      }
      labels.push(label);
    }
  });
  const graph = `${chains.join(";")};${labels.map((l) => `[${l}]`).join("")}concat=n=${labels.length}:v=1:a=0[out]`;
  return [
    "-y", ...inputs, ...badgeInputs,
    "-filter_complex", graph,
    "-map", "[out]", "-an",
    "-c:v", "libx264", "-pix_fmt", "yuv420p",
    path.join(outDir, `${cut.name}.mp4`),
  ];
}

function main(manifest) {
  const cut = JSON.parse(execFileSync("yq", ["-o=json", ".", manifest], { encoding: "utf8" }));
  const recordDir = process.env.RECORD_DIR ?? path.join(root, "out/record");
  const outDir = process.env.CUTS_OUT ?? path.join(root, "out/cuts");
  const clips = {};
  for (const id of cut.clips) {
    const video = path.join(recordDir, id, "video.webm");
    if (!fs.existsSync(video)) {
      console.error(`compose: clip ${id} has no video at ${video}`);
      process.exit(1);
    }
    const marksFile = path.join(recordDir, id, "marks.json");
    const spans = fs.existsSync(marksFile) ? JSON.parse(fs.readFileSync(marksFile, "utf8")).spans : [];
    const dur = execFileSync(
      "ffprobe",
      ["-v", "error", "-show_entries", "format=duration", "-of", "default=nw=1:nk=1", video],
      { encoding: "utf8" },
    );
    clips[id] = { video, durationMs: Math.round(parseFloat(dur) * 1000), spans };
  }
  const filters = spawnSync("ffmpeg", ["-hide_banner", "-filters"], { encoding: "utf8" }).stdout ?? "";
  const hasRsvg = spawnSync("rsvg-convert", ["--version"]).status === 0;
  const badge = /\bdrawtext\b/.test(filters) ? "drawtext" : hasRsvg ? "overlay" : "none";
  if (badge === "none") console.warn("compose: neither ffmpeg drawtext nor rsvg-convert is available; sped-up spans will not carry a badge");
  fs.mkdirSync(outDir, { recursive: true });
  const badgeImages = {};
  if (badge === "overlay") {
    const tmp = fs.mkdtempSync(path.join(os.tmpdir(), "compose-badges-"));
    for (const c of Object.values(clips)) {
      for (const seg of segments(c.durationMs, c.spans, cut.speed)) {
        if (!seg.badge || badgeImages[seg.badge]) continue;
        const png = path.join(tmp, `badge${Object.keys(badgeImages).length}.png`);
        const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="220" height="56"><rect width="220" height="56" rx="28" fill="#111" fill-opacity="0.8"/><text x="110" y="37" font-family="Helvetica, Arial, sans-serif" font-size="26" fill="#fff" text-anchor="middle">${seg.badge}</text></svg>`;
        execFileSync("rsvg-convert", ["-o", png], { input: svg });
        badgeImages[seg.badge] = png;
      }
    }
  }
  const args = ffmpegArgs(cut, clips, { badge, badgeImages, outDir });
  console.log(["ffmpeg", ...args].join(" "));
  const r = spawnSync("ffmpeg", args, { stdio: "inherit" });
  process.exit(r.status ?? 1);
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  if (!process.argv[2]) {
    console.error("usage: node smoke/compose.mjs <cut.yaml>");
    process.exit(2);
  }
  main(process.argv[2]);
}
