import { test } from "@playwright/test";
import fs from "node:fs";
import path from "node:path";
import { guardCoreClip } from "./guard.mjs";
import { startClip } from "./marks.mjs";
import { installOverlay, highlight as hl, glide as gl } from "./overlay.mjs";

// clip("C1", "Switch brands", async ({ page, marks, highlight, glide }) => {...})
// options.brand "install": the clip's brand is the install's, so install-level
// pages are allowed (see guard.mjs). The default is a workspace brand.
export function clip(id, title, body, options = {}) {
  test(`${id} ${title}`, async ({ page }, testInfo) => {
    await installOverlay(page);
    const assertClean = guardCoreClip(page, testInfo, options);
    const marks = startClip(testInfo);
    try {
      await body({
        page,
        marks,
        highlight: (locator, ms) => hl(page, locator, ms),
        glide: (locator) => gl(page, locator),
      });
    } finally {
      marks.save();
      const video = page.video();
      await page.close();
      if (video) {
        fs.mkdirSync(marks.dir, { recursive: true });
        await video.saveAs(path.join(marks.dir, "video.webm"));
      }
    }
    assertClean();
  });
}
