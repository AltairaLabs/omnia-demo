// P2 "Your customers": the workspaces list (the header switcher; this build
// has no /workspaces page), then into Larkmere Mutual.
import { expect } from "@playwright/test";
import { clip } from "../lib/record/clip.mjs";

clip("P2", "Your customers", async ({ page, highlight, glide }) => {
  await page.goto("/console");
  const brand = page.getByRole("img", { name: "Halvern Cloud" }).or(page.getByText("Halvern Cloud")).first();
  await expect(brand).toBeVisible({ timeout: 30_000 });
  const switcher = page.getByRole("button", { name: /\s(owner|editor|viewer)$/i }).first();
  await glide(switcher);
  await switcher.click();
  const item = page.getByRole("menuitem", { name: /^Larkmere Mutual/ });
  await expect(item).toBeVisible();
  await glide(item);
  await highlight(item, 2000);
  await item.click();
  await expect(switcher).toHaveAccessibleName(/^Larkmere Mutual/, { timeout: 30_000 });
  const logo = page.getByRole("img", { name: /Larkmere/ }).first();
  await expect(logo).toBeVisible({ timeout: 30_000 });
  await highlight(logo, 3000);
  await highlight(switcher, 2000);
});
