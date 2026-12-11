// C13 costs for a workspace: Larkmere's Costs page, reached from the sidebar of
// the workspace's own Console (not an install-level path). The 24h total and
// the per-agent breakdown come from the workspace's real session spend, so a
// non-zero dollar figure only appears if the workspace has actually spent.
import { expect } from "@playwright/test";
import { clip } from "../lib/record/clip.mjs";

clip("C13", "Costs for a workspace", async ({ page, highlight, glide }) => {
  await page.goto("/console");
  const switcher = page.getByRole("button", { name: /\s(owner|editor|viewer)$/i }).first();
  await expect(switcher).toBeVisible({ timeout: 30_000 });
  await glide(switcher);
  await switcher.click();
  const item = page.getByRole("menuitem", { name: /^Larkmere Mutual/ });
  await expect(item).toBeVisible();
  await glide(item);
  await item.click();
  await expect(page.getByRole("img", { name: "Larkmere Mutual", exact: true })).toBeVisible({ timeout: 30_000 });

  const costs = page.getByRole("link", { name: "Costs", exact: true });
  await glide(costs);
  await costs.click();
  await expect(page.getByRole("heading", { name: "Costs", exact: true })).toBeVisible({ timeout: 30_000 });

  const total = page.getByText("Total Cost (24h)", { exact: true });
  await expect(total).toBeVisible();
  await highlight(total, 2500);
  // A non-zero dollar figure: not $0, $0.00 or $0.0000.
  const figure = page.getByText(/^\$(?!0(\.0+)?$)\d+(\.\d+)?$/).first();
  await expect(figure).toBeVisible();
  await highlight(figure, 2500);

  const breakdown = page.getByText("Cost Breakdown by Agent", { exact: true });
  await glide(breakdown);
  await highlight(breakdown, 2500);
  await expect(page.getByRole("cell", { name: /^mortgage-underwriting/ })).toBeVisible();
});
