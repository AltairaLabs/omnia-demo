// The clip recorder: scripted Playwright specs (clips/*.clip.mjs) driving the
// real dashboard with video on. Run with `make record [CLIP=C1]`.
import { defineConfig } from "@playwright/test";
import { authFile } from "./lib/env.mjs";

const baseURL = process.env.SMOKE_BASE_URL;
if (!baseURL) {
  throw new Error("SMOKE_BASE_URL is not set: run the recorder with `make record`");
}

const size = { width: 1440, height: 900 };

export default defineConfig({
  testDir: "./clips",
  testMatch: "*.clip.mjs",
  workers: 1,
  fullyParallel: false,
  retries: 0,
  timeout: 15 * 60 * 1000,
  reporter: [["list"]],
  // Not out/record: Playwright empties its outputDir at the start of every run,
  // which would delete the other clips' video.webm and marks.json (written to
  // out/record/<id>/ by lib/record/clip.mjs).
  outputDir: "../out/record-results",
  use: {
    baseURL,
    storageState: authFile,
    viewport: size,
    video: { mode: "on", size },
    launchOptions: { slowMo: 150 },
  },
});
