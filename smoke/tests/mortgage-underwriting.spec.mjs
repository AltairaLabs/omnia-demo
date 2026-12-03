// demos/mortgage-underwriting/RUNBOOK.md, "From the dashboard — the demo
// path" and "The two cases", live: the refused income_verify, its compliant
// retry, and the one request the supplier received.
import { test, expect } from "@playwright/test";
import { invokeFunction, openSession, logsSince } from "../lib/console.mjs";

const ns = "larkmere-mutual";
const fn = "mortgage-underwriting";

test("mortgage underwriting: raw statements refused, the retry within policy succeeds, REFER", async ({ page }) => {
  const since = new Date();
  let referred;

  await test.step("APP-2026-00417 comes back REFER, on affordability", async () => {
    referred = await invokeFunction(page, "Larkmere Mutual", fn, { case_ref: "APP-2026-00417" });
    expect(referred.shown).toMatch(/\bSuccess\b/);
    expect(referred.shown).toMatch(/"recommendation":\s*"REFER"/);
    expect(referred.shown).toMatch(/affordab/i);
  });

  await test.step("its session: income_verify refused by the policy, then the same call succeeds", async () => {
    const shown = await openSession(page, referred.id);
    const calls = [...shown.matchAll(/income_verify\s+(\w+)/g)].map((m) => m[1]);
    expect(calls).toEqual(["Blocked", "Done"]);
    // The refusal's own words, on the blocked card.
    expect(shown).toMatch(/income_verify\s+Blocked\s+Raw bank statement data may not be sent/);
    for (const tool of ["case_fetch", "credit_report", "property_valuation", "affordability_assess", "aml_screen", "case_note_write"]) {
      expect(shown).toMatch(new RegExp(`${tool}\\s+Done`));
    }
  });

  await test.step("APP-2026-00312, the control, runs clean and is approved", async () => {
    const clean = await invokeFunction(page, "Larkmere Mutual", fn, { case_ref: "APP-2026-00312" });
    expect(clean.shown).toMatch(/\bSuccess\b/);
    expect(clean.shown).toMatch(/"recommendation":\s*"APPROVE"/);
  });

  await test.step("the broker refused raw statements, and the supplier received one request per case", async () => {
    const broker = logsSince(ns, fn, since);
    expect(broker).toMatch(/deny-raw-statement-egress|deny-transaction-detail-egress/);
    const supplier = logsSince(ns, "mortgage-income-verify", since);
    expect(supplier.match(/tool request received: tool=income_verify ref=APP-2026-00417\b/g)?.length ?? 0).toBe(1);
    expect(supplier.match(/tool request received: tool=income_verify ref=APP-2026-00312\b/g)?.length ?? 0).toBe(1);
  });
});
