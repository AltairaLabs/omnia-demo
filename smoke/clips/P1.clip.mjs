// P1 cold open: the install's own sign-in page, then the workspaces list.
// One page throughout: cookies are cleared to show /login signed out, then the
// saved session's cookies are put back (no sign-in happens here).
//
// This Omnia build has no /workspaces page (it 404s); the workspaces list is
// the header workspace switcher, so that is what the clip opens.
import fs from "node:fs";
import { expect } from "@playwright/test";
import { clip } from "../lib/record/clip.mjs";
import { authFile } from "../lib/env.mjs";

clip("P1", "Cold open: Halvern Cloud sign-in", async ({ page, highlight, glide }) => {
  const saved = JSON.parse(fs.readFileSync(authFile, "utf8"));
  await page.context().clearCookies();
  await page.goto("/login");
  const name = page.getByText("Halvern Cloud").first();
  await expect(name).toBeVisible({ timeout: 30_000 });
  await glide(name);
  await highlight(name, 3000);

  await page.context().addCookies(saved.cookies);
  await page.goto("/console");
  // The install brand, on the Default workspace: the sidebar logo (alt text
  // while the logo image is unpublished).
  const brand = page.getByRole("img", { name: "Halvern Cloud" }).or(page.getByText("Halvern Cloud")).first();
  await expect(brand).toBeVisible({ timeout: 30_000 });
  await highlight(brand, 2500);
  const switcher = page.getByRole("button", { name: /\s(owner|editor|viewer)$/i }).first();
  await glide(switcher);
  await switcher.click();
  const list = page.getByText("Workspaces", { exact: true });
  await expect(list).toBeVisible();
  await expect(page.getByRole("menuitem", { name: /^Larkmere Mutual/ })).toBeVisible();
  await highlight(list, 3000);
});
