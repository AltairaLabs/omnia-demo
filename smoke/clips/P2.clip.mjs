// P2 "Your customers": the workspace switcher (this build has no /workspaces
// page), then into Larkmere Mutual, where the sidebar logo changes.
import { expect } from "@playwright/test";
import { clip } from "../lib/record/clip.mjs";

clip("P2", "Your customers", async ({ page, highlight, glide }) => {
  await page.goto("/console");
  const install = page.getByRole("img", { name: "Halvern Cloud", exact: true });
  await expect(install).toBeVisible({ timeout: 30_000 });
  const switcher = page.getByRole("button", { name: /\s(owner|editor|viewer)$/i }).first();
  await glide(switcher);
  await switcher.click();
  const item = page.getByRole("menuitem", { name: /^Larkmere Mutual/ });
  await expect(item).toBeVisible();
  await glide(item);
  await highlight(item, 2000);
  await item.click();
  // Only Larkmere's workspace brand produces this logo; the install's is gone.
  const logo = page.getByRole("img", { name: "Larkmere Mutual", exact: true });
  await expect(logo).toBeVisible({ timeout: 30_000 });
  await expect(install).toHaveCount(0);
  await highlight(logo, 3000);
});
