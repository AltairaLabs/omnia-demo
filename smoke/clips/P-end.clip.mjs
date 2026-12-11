// P-end: the static end card, held for 5 s.
import path from "node:path";
import { fileURLToPath } from "node:url";
import { expect } from "@playwright/test";
import { clip } from "../lib/record/clip.mjs";

const card = path.join(path.dirname(fileURLToPath(import.meta.url)), "end-card.html");

clip("P-end", "End card", async ({ page }) => {
  await page.goto(`file://${card}`);
  await expect(page.getByText("Your brand. Your cloud. Your customers.")).toBeVisible();
  await page.waitForTimeout(5000);
});
