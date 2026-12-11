// P1 cold open: the install's own sign-in page, then the Console with its
// workspace switcher. One page throughout: cookies are cleared to show /login
// signed out, then the saved session's cookies are put back (nothing signs in).
//
// This Omnia build has no /workspaces page (it 404s); the workspace switcher
// in the header is the list of workspaces, so that is what the clip opens.
import fs from "node:fs";
import { expect } from "@playwright/test";
import { clip } from "../lib/record/clip.mjs";
import { authFile } from "../lib/env.mjs";

clip("P1", "Cold open: Halvern Cloud sign-in", async ({ page, highlight, glide }) => {
  const saved = JSON.parse(fs.readFileSync(authFile, "utf8"));
  await page.context().clearCookies();
  await page.goto("/login");
  // Signed out: the sign-in control is on screen.
  await expect(page.getByRole("button", { name: /Sign in with Microsoft/ })).toBeVisible({ timeout: 30_000 });
  const name = page.getByText("Sign in to Halvern Cloud", { exact: true });
  await expect(name).toBeVisible();
  await expect(page.getByText(/Omnia/)).toHaveCount(0);
  await glide(name);
  await highlight(name, 3000);

  await page.context().addCookies(saved.cookies);
  await page.goto("/console");
  // The install brand on the Default workspace: the sidebar logo, whose alt is
  // the install's productName.
  const brand = page.getByRole("img", { name: "Halvern Cloud", exact: true });
  await expect(brand).toBeVisible({ timeout: 30_000 });
  await expect(page.getByText(/Omnia/)).toHaveCount(0);
  await highlight(brand, 2500);
  const switcher = page.getByRole("button", { name: /\s(owner|editor|viewer)$/i }).first();
  await glide(switcher);
  await switcher.click();
  await expect(page.getByText("Workspaces", { exact: true })).toBeVisible();
  const item = page.getByRole("menuitem", { name: /^Larkmere Mutual/ });
  await expect(item).toBeVisible();
  await highlight(item, 3000);
});
