// C1 switch brands: Larkmere -> Wrenmoor -> Halvern Partners with the header
// workspace switcher; each re-skins. Stays off install-level paths.
import { expect } from "@playwright/test";
import { clip } from "../lib/record/clip.mjs";

const NAMES = {
  "Larkmere Mutual": /^Larkmere Mutual/,
  "Wrenmoor Energy": /^Wrenmoor Energy/,
  "Halvern Partners": /^Halvern Partners(?! Research)/,
};

clip("C1", "Switch brands", async ({ page, highlight, glide }) => {
  await page.goto("/console");
  const switcher = page.getByRole("button", { name: /\s(owner|editor|viewer)$/i }).first();
  await expect(switcher).toBeVisible({ timeout: 30_000 });
  for (const [name, re] of Object.entries(NAMES)) {
    await glide(switcher);
    await switcher.click();
    const item = page.getByRole("menuitem", { name: re });
    await expect(item).toBeVisible();
    await glide(item);
    await item.click();
    await expect(switcher).toHaveAccessibleName(re, { timeout: 30_000 });
    await page.waitForLoadState("networkidle").catch(() => {});
    await highlight(switcher, 2500);
  }
});
