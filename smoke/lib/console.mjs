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
}

// kubectl runs kubectl against the site's cluster and returns its output.
export function kubectl(...args) {
  return execFileSync("kubectl", ["--context", kubeContext(), ...args], { encoding: "utf8", maxBuffer: 64 << 20 });
}

// logsSince returns a deployment's logs (all containers) since a time.
export function logsSince(namespace, deployment, since) {
  return kubectl("-n", namespace, "logs", `deploy/${deployment}`, "--all-containers", `--since-time=${since.toISOString()}`);
}
