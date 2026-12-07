// demos/claims-triage/FLOOD-RUNBOOK.md, beat 4: the flood guidance is published
// to Larkmere's intranet with hack/publish-document.sh, which returns once
// memory can find it, and the claims-triage session's system prompt then shows
// the flood-claims passage under "The society's guidance". The page is removed
// again with --remove in afterAll, also when the test fails. This does not
// toggle claimsTriage.floodRule: the guidance reaches the prompt either way.
//
// GAP: no other spec opens a session's system prompt, and smoke/lib has no
// helper for it, so this reads what openSession returns (the session page's
// text) and expects the system prompt to be part of it. If the Console shows
// the system prompt behind a control, add a helper to smoke/lib/console.mjs
// that opens it; this spec's selector-free check then needs no other change.
import { execFileSync } from "node:child_process";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { test, expect } from "@playwright/test";
import { invokeFunction, openSession } from "../lib/console.mjs";
import { kubeContext } from "../lib/env.mjs";

const repo = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");

// The editor's script, against the site's cluster. The ingest run it waits for
// takes minutes, so it has its own generous timeout.
function publish(...args) {
  return execFileSync("bash", [path.join(repo, "hack/publish-document.sh"), ...args], {
    cwd: repo,
    env: { ...process.env, CONTEXT: kubeContext() },
    encoding: "utf8",
    timeout: 15 * 60_000,
  });
}

const remove = () => publish("--remove", "flood-claims", "larkmere-mutual", "member-guidance");

test.describe.configure({ mode: "serial" });
test.setTimeout(30 * 60_000);

test.afterAll(() => {
  // A failed cleanup is logged, not thrown: it must not mask the test's result.
  try {
    remove();
  } catch (err) {
    console.error(`removing the flood-claims page failed: ${err.stderr || err.message}`);
  }
});

test("flood guidance published to the intranet shows under The society's guidance", async ({ page }) => {
  publish("demos/claims-triage/flood-claims.md", "larkmere-mutual", "member-guidance");

  const { id } = await invokeFunction(page, "Larkmere Mutual", "claims-triage", {
    claim_ref: "LM-40751",
    peril: "Flood",
  });
  const session = await openSession(page, id, { until: /The society's guidance/ });
  const guidance = session.slice(session.indexOf("The society's guidance"));
  expect(guidance).toMatch(/Flood Response/);
  expect(guidance).toMatch(/within one working day/);
});
