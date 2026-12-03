// demos/claims-triage/RUNBOOK.md, "The beats" 1-3, live: £180 settles, £990
// is held for a claims handler, and settles once the handler approves.
import { execFileSync } from "node:child_process";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { test, expect } from "@playwright/test";
import { invokeFunction, openSession, kubectl, logsSince } from "../lib/console.mjs";
import { kubeContext } from "../lib/env.mjs";

const ns = "larkmere-mutual";
const fn = "claims-triage";
const repo = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");

// The runbook's claims handler (a ServiceAccount, through a script: Omnia has
// no referrals page yet, #4248).
function handler(...args) {
  return execFileSync("bash", [path.join(repo, "demos/claims-triage/hack/handler.sh"), ...args], {
    cwd: repo,
    env: { ...process.env, CONTEXT: kubeContext() },
    encoding: "utf8",
  });
}

const count = (text, re) => text.match(re)?.length ?? 0;
const settles = (since) => count(logsSince(ns, "claims-systems", since), /tool request received: tool=claim_settle\b/g);

test("claims triage: £180 settles, £990 waits for a person and settles on approval", async ({ page }) => {
  // The claims system keeps its state in memory: restart it (RUNBOOK: Before
  // each take), and give it a few seconds after it reports ready.
  kubectl("-n", ns, "rollout", "restart", "deploy/claims-systems");
  kubectl("-n", ns, "rollout", "status", "deploy/claims-systems", "--timeout=180s");
  await page.waitForTimeout(10_000);
  const since = new Date();

  await test.step("beat 1: LM-40733 (£180) settles", async () => {
    const { shown } = await invokeFunction(page, "Larkmere Mutual", fn, { claim_ref: "LM-40733" });
    expect(shown).toMatch(/\bSuccess\b/);
    expect(shown).toMatch(/SETTLED/);
    expect(settles(since)).toBe(1);
  });

  let held;
  await test.step("beat 2: LM-40718 (£990) is held by the broker, and nothing is paid", async () => {
    held = await invokeFunction(page, "Larkmere Mutual", fn, { claim_ref: "LM-40718" }, { until: /\b(Success|Failed|Held|Pending)\b/i });
    expect(held.shown).not.toMatch(/SETTLED/);
    // The broker's decision: claim_settle referred, by the delegated-authority rule, held.
    const decision = (line) =>
      /claim_settle/.test(line) && /refer-settlement-above-delegated-authority/.test(line) && /\bhold\b/.test(line);
    await expect.poll(() => logsSince(ns, fn, since).split("\n").some(decision), { timeout: 30_000 }).toBe(true);
    const claims = logsSince(ns, "claims-systems", since);
    expect(count(claims, /tool request received: tool=claim_fetch\b/g)).toBe(2);
    expect(settles(since)).toBe(1);
  });

  await test.step("beat 3: the claims handler approves, and the held call settles the claim", async () => {
    // This take's referral: pending, for LM-40718, raised since the take began.
    const waiting = handler("list")
      .split("\n")
      .find((l) => /\bpending\b/.test(l) && /LM-40718/.test(l) && new Date(l.match(/raised (\S+)/)?.[1]) >= since);
    expect(waiting, "a pending referral for LM-40718").toBeTruthy();
    expect(waiting).toMatch(/"amount_pence":99000/);
    const approved = handler("approve", waiting.split(/\s+/)[0]);
    expect(approved).toMatch(/approved by .*claims-handler/);
    await expect.poll(() => settles(since), { timeout: 60_000 }).toBe(2);
    const session = await openSession(page, held.id, { until: /Completed[\s\S]*SETTLED|SETTLED[\s\S]*Completed/ });
    expect(session).toMatch(/claim_settle\s+Done/);
  });
});
