// C4 budget hit: Halvern Research is over its daily budget, so the platform
// refuses to spend more. Halvern Research has no workspace brand, and the
// Workspace Settings page is an install-level page, so this clip is on the
// install brand ({ brand: "install" } switches the core-clip guard off).
// State comes from `make operator-demo-prep`: the daily budget is exceeded and
// research-run keeps firing, so the budget gate skips each fire.
import { expect } from "@playwright/test";
import { clip } from "../lib/record/clip.mjs";

clip(
  "C4",
  "Budget hit",
  async ({ page, highlight, glide }) => {
    await page.goto("/console");
    const switcher = page.getByRole("button", { name: /\s(owner|editor|viewer)$/i }).first();
    await expect(switcher).toBeVisible({ timeout: 30_000 });
    await glide(switcher);
    await switcher.click();
    const item = page.getByRole("menuitem", { name: /^Halvern Partners Research/ });
    await expect(item).toBeVisible();
    await glide(item);
    await item.click();

    // The workspace's own page: its WithinBudget condition is false.
    const gear = page.getByTestId("workspace-settings-gear");
    await glide(gear);
    await gear.click();
    await expect(page.getByRole("img", { name: "Halvern Cloud", exact: true })).toBeVisible({ timeout: 30_000 });
    const row = page.getByRole("row", { name: /WithinBudget/ });
    await expect(row).toBeVisible({ timeout: 30_000 });
    await expect(row).toContainText("False");
    await expect(row).toContainText("DailyBudgetExceeded");
    await row.scrollIntoViewIfNeeded(); // the overlay does not scroll; the audience must see it
    await glide(row);
    await highlight(row, 4000);

    // The research function's schedule: the fire it skipped, and why.
    const functions = page.getByRole("link", { name: "Functions", exact: true });
    await glide(functions);
    await functions.click();
    const card = page.getByRole("link", { name: /^research\b/ }).first();
    await expect(card).toBeVisible({ timeout: 30_000 });
    await glide(card);
    await card.click();
    const tab = page.getByRole("tab", { name: "Schedules" });
    await glide(tab);
    await tab.click();
    const schedule = page.getByText("research-run", { exact: true }).first();
    await expect(schedule).toBeVisible({ timeout: 30_000 });
    await glide(schedule);
    await schedule.click();
    const skip = page.getByText(/Last skip .*WorkspaceBudgetExceeded/);
    await expect(skip).toBeVisible({ timeout: 30_000 });
    // The past fires load after the skip line appears and push it down, below the panel's fold; expand the panel so the line is on screen.
    await expect(page.getByRole("link", { name: "Session" }).first()).toBeVisible({ timeout: 30_000 });
    const expand = page.getByRole("button", { name: "Expand panel" });
    await glide(expand);
    await expand.click();
    await skip.scrollIntoViewIfNeeded();
    await glide(skip);
    await highlight(skip, 4000);
  },
  { brand: "install" },
);
