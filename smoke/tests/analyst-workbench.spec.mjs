// demos/analyst-workbench/RUNBOOK.md, "On stage" beat 1, live. Its kit can't
// catch what broke here: the sandbox's filesystem, its NetworkPolicy to the
// data service, and whether the analyst can see the chart at all.
import { test, expect } from "@playwright/test";
import { openAgent } from "../lib/console.mjs";

test("analyst workbench: real figures and a chart the analyst can see", async ({ page }) => {
  const chat = await openAgent(page, "Wrenmoor Energy", "analyst-workbench");
  // A first call can wait for a sandbox node, the image pull and the VM boot.
  const reply = await chat.say("What was Wrenmoor Edge's capacity factor each day last week? Chart it.", {
    timeout: 12 * 60_000,
    settleMs: 15_000,
  });
  // Figures from the data service: a percentage for the days asked about.
  expect(reply.match(/\d{1,2}(\.\d+)?\s?%/g)?.length ?? 0).toBeGreaterThanOrEqual(5);
  // The chart, drawn in the reply, since the Console can't show the PNG
  // (Omnia #4612).
  expect(reply).toContain("█");
  expect(reply).not.toMatch(/permission denied|timed out|URLError|I will (fix|re-?run)/i);
});
