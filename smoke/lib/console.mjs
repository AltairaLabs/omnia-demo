// Drives the dashboard Console the way a person does: pick the workspace,
// open a tab, choose the agent, type, read what appears on screen. The
// assertions run on the text a person would read, not on what the agent
// produced somewhere else (a file, a log): that gap is how the analyst
// workbench passed its kit with a chart nobody could see.
import { execFileSync } from "node:child_process";
import { expect, test } from "@playwright/test";
import { kubeContext } from "./env.mjs";

// openAgent starts a new Console conversation with an agent in a workspace.
export async function openAgent(page, workspace, agent) {
  await page.goto("/console");
  await chooseWorkspace(page, workspace);
  await page.getByRole("button", { name: "New tab" }).click();
  await page.getByRole("combobox", { name: "Agent" }).click();
  await page.getByRole("option", { name: agent, exact: true }).click();
  await page.getByRole("button", { name: "Start Conversation" }).click();
  await expect(page.getByText("Connected", { exact: true })).toBeVisible({ timeout: 60_000 });
  return new Conversation(page);
}

// The switcher is the header button named "<workspace> <role>", e.g.
// "Wrenmoor Energy owner"; its menu items start with each workspace's name.
async function chooseWorkspace(page, workspace) {
  const switcher = page.getByRole("button", { name: /\s(owner|editor|viewer)$/i }).first();
  await expect(switcher).toBeVisible({ timeout: 30_000 });
  const current = (await switcher.getAttribute("aria-label")) || (await switcher.innerText());
  if (current.replace(/\s+/g, " ").trim().toLowerCase().startsWith(workspace.toLowerCase())) return;
  await switcher.click();
  await page.getByRole("menuitem", { name: new RegExp(`^${escape(workspace)}`) }).click();
  await expect(switcher).toHaveAccessibleName(new RegExp(`^${escape(workspace)}`), { timeout: 30_000 });
}

function escape(s) {
  return s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

// Still working: a tool card that is running, or the notice the Console shows
// while a sandbox waits for a node or starts. A turn can sit on one of these
// for minutes without the text changing.
const PENDING = /\bRunning\b|Waiting for a node|Waiting For A Node|\bStarting\b/;

export class Conversation {
  constructor(page) {
    this.page = page;
  }

  // say sends a message, waits for the agent to finish answering, and returns
  // everything the Console shows after the message: the replies and any
  // tool-call cards. It waits for the answer to stop changing, then for the
  // message box to accept input again, so the next beat never lands while a
  // turn is in flight.
  async say(text, { timeout = 3 * 60_000, settleMs = 5_000 } = {}) {
    const box = this.page.getByRole("textbox", { name: "Message" });
    await expect(box).toBeEditable({ timeout: 60_000 });
    const transcript = this.page.locator("main");
    await box.fill(text);
    await box.press("Enter");

    const deadline = Date.now() + timeout;
    let last = "";
    let stableSince = Date.now();
    for (;;) {
      const all = await transcript.innerText();
      const at = all.lastIndexOf(text);
      const after = at >= 0 ? all.slice(at + text.length) : "";
      if (after !== last) {
        last = after;
        stableSince = Date.now();
      } else if (/Assistant/.test(after) && !PENDING.test(after) && Date.now() - stableSince >= settleMs) {
        break;
      }
      if (Date.now() > deadline) {
        throw new Error(`no settled reply within ${timeout / 1000}s to: ${text}\nshown so far:\n${after}`);
      }
      await this.page.waitForTimeout(500);
    }
    await expect(box).toBeEditable({ timeout: 60_000 });
    // The session's status line ("Session: 1467bb2b-463... Connected") turns
    // to Error when the connection fails; a tool card's own "Error" label (a
    // refused call) is part of the demo, not a failure.
    const shown = await transcript.innerText();
    if (/Session:\s*\S+\s*Error\b|too many in-flight requests/.test(shown)) {
      throw new Error(`the Console shows a session error after: ${text}\n${last}`);
    }
    await test.info().attach(`reply: ${text.slice(0, 60)}`, { body: last, contentType: "text/plain" });
    return last;
  }

  // session opens this conversation's session in the dashboard (Sessions, the
  // row) and returns its transcript, where tool calls the Console doesn't
  // draw (a memory__recall) are shown. The Console names the session only by
  // a prefix; the Sessions list has the full id.
  async session(options) {
    const status = await this.page.getByText(/^Session: /).innerText();
    const prefix = status.replace(/^Session:\s*/, "").replace(/\.+$/, "");
    const uuid = new RegExp(`${escape(prefix)}[0-9a-f-]*`);
    await this.page.goto("/sessions");
    await expect(this.page.locator("main")).toContainText(uuid, { timeout: 60_000 });
    const id = (await this.page.locator("main").innerText()).match(uuid)[0];
    return openSession(this.page, id, options);
  }
}

// invokeFunction runs a function from its Test tab (Functions, <name>, Test),
// as an operator does, and waits until the result panel matches `until`. It
// returns what the panel shows and the invocation's id, which is also its
// session's.
export async function invokeFunction(page, workspace, name, input, { timeout = 3 * 60_000, until = /\b(Success|Failed)\b/ } = {}) {
  await page.goto("/console");
  await chooseWorkspace(page, workspace);
  await page.goto(`/functions/detail?name=${encodeURIComponent(name)}`);
  await page.getByRole("tab", { name: "Test" }).click();
  for (const [field, value] of Object.entries(input)) {
    await page.getByRole("textbox", { name: new RegExp(`^${escape(field)}\\b`) }).fill(value);
  }
  await page.getByRole("button", { name: "Run", exact: true }).click();
  await expect(page).toHaveURL(/[?&]invocation=/, { timeout: 60_000 });
  const id = new URL(page.url()).searchParams.get("invocation");

  const deadline = Date.now() + timeout;
  let shown = "";
  for (;;) {
    const all = await page.locator("main").innerText();
    shown = all.slice(all.lastIndexOf("Wait for the result"));
    if (until.test(shown) && !/Running\.\.\./.test(shown)) break;
    if (Date.now() > deadline) throw new Error(`${name} ${JSON.stringify(input)}: no result within ${timeout / 1000}s\nshown:\n${shown}`);
    await page.waitForTimeout(1_000);
  }
  await test.info().attach(`result: ${name} ${JSON.stringify(input)}`, { body: shown, contentType: "text/plain" });
  return { id, shown };
}

// openSession opens a session's transcript in the dashboard (Sessions, the
// session) and returns what it shows. A brand-new session can 404 on a direct
// URL for a minute, so it retries.
export async function openSession(page, id, { until = /Completed/, timeout = 3 * 60_000 } = {}) {
  const deadline = Date.now() + timeout;
  for (;;) {
    await page.goto(`/sessions/detail?id=${id}`);
    const heading = page.getByRole("heading", { name: id, level: 1 });
    const ok = await heading.waitFor({ timeout: 20_000 }).then(() => true, () => false);
    if (ok) {
      await page.waitForTimeout(3_000);
      const shown = await page.locator("main").innerText();
      if (until.test(shown)) {
        await test.info().attach(`session: ${id}`, { body: shown, contentType: "text/plain" });
        return shown;
      }
    }
    if (Date.now() > deadline) throw new Error(`session ${id} did not show ${until} within ${timeout / 1000}s`);
    await page.waitForTimeout(10_000);
  }
}

// openSystemPrompt opens a session's transcript, expands its collapsed "System
// prompt" row (a button named "System prompt <name> <n> variable(s)") and
// returns what the page then shows, system prompt text included.
export async function openSystemPrompt(page, id, options) {
  await openSession(page, id, { until: /System prompt/, ...options });
  await page.getByRole("button", { name: /^System prompt/ }).first().click();
  const main = page.locator("main");
  await page.waitForTimeout(1_000);
  const shown = await main.innerText();
  await test.info().attach(`system prompt: ${id}`, { body: shown, contentType: "text/plain" });
  return shown;
}

// kubectl runs kubectl against the site's cluster and returns its output.
export function kubectl(...args) {
  return execFileSync("kubectl", ["--context", kubeContext(), ...args], { encoding: "utf8", maxBuffer: 64 << 20 });
}

// logsSince returns a deployment's logs (all containers) since a time.
export function logsSince(namespace, deployment, since) {
  return kubectl("-n", namespace, "logs", `deploy/${deployment}`, "--all-containers", `--since-time=${since.toISOString()}`);
}
