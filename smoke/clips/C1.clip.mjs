// C1 switch brands: Larkmere -> Wrenmoor -> Halvern Partners with the header
// workspace switcher; each re-skins. Stays off install-level paths.
// Each workspace's productName is its display name, and the sidebar logo's alt
// is the productName, so the logo assertion proves the workspace brand applied.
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
    const logo = page.getByRole("img", { name, exact: true });
    await expect(logo).toBeVisible({ timeout: 30_000 });
    await expect(page.getByRole("img")).toHaveCount(1);
    await highlight(logo, 2500);
  }
});
