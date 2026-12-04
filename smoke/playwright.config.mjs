// The live smoke test. It needs a signed-in browser session (`make
// smoke-login` saves one) and the dashboard's address, which comes from your
// site.yaml (`make smoke` passes it): nothing site-specific is committed here.
import { defineConfig } from "@playwright/test";
import { authFile } from "./lib/env.mjs";

const baseURL = process.env.SMOKE_BASE_URL;
if (!baseURL) {
  throw new Error("SMOKE_BASE_URL is not set: run the smoke test with `make smoke`");
}

export default defineConfig({
  testDir: "./tests",
  // One demo at a time: beats share the cluster's stubs, and a person runs
  // the demo one take at a time too.
  workers: 1,
  fullyParallel: false,
  retries: 0,
  // A first sandbox call can wait for a node to be added; the handler allows 8m.
  timeout: 15 * 60 * 1000,
  reporter: [["list"], ["html", { open: "never", outputFolder: "../out/smoke-report" }]],
  outputDir: "../out/smoke-results",
  use: {
    baseURL,
    storageState: authFile,
    viewport: { width: 1600, height: 1000 },
    video: "retain-on-failure",
    screenshot: "only-on-failure",
    trace: "retain-on-failure",
  },
});
