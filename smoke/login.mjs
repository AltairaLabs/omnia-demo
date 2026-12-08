// Opens a real browser on the dashboard so you can sign in yourself, then
// saves the session for the smoke test. Nothing here types a password.
//
//   make smoke-login
import fs from "node:fs";
import path from "node:path";
import { chromium } from "@playwright/test";
import { authFile } from "./lib/env.mjs";

const baseURL = process.env.SMOKE_BASE_URL;
if (!baseURL) throw new Error("SMOKE_BASE_URL is not set: run `make smoke-login`");

const browser = await chromium.launch({ headless: false });
const context = await browser.newContext();
const page = await context.newPage();
await page.goto(new URL("/console", baseURL).toString());
console.log("Sign in in the browser window. This waits until the Console has loaded (10 minutes at most).");
await page.getByRole("button", { name: "New tab" }).waitFor({ timeout: 10 * 60 * 1000 });
fs.mkdirSync(path.dirname(authFile), { recursive: true, mode: 0o700 });
await context.storageState({ path: authFile });
fs.chmodSync(authFile, 0o600);
console.log(`Saved the session to ${authFile}`);
await browser.close();
