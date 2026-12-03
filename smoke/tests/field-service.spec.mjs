// demos/field-service/RUNBOOK.md, "The beats" 1, live: the copilot answers
// from the field manual it looks up, and the lookup is on screen. Beats 2-4
// (edit the manual, re-ingest, ask again) change the tenant's documents, so
// a person runs them.
import { test, expect } from "@playwright/test";
import { openAgent } from "../lib/console.mjs";

test("field service: the next isolation steps, from the manual", async ({ page }) => {
  const chat = await openAgent(page, "Wrenmoor Energy", "field-service");
  const reply = await chat.say(
    "I've opened the points of isolation on an HV ring main unit and locked them off. What exactly do I do next?",
  );
  // The manual's steps, in the manual's order.
  const caution = reply.search(/caution notice/i);
  const proveDead = reply.search(/prove (it )?dead|proving dead/i);
  const earths = reply.search(/(apply|circuit main|drain) earths?/i);
  expect(caution).toBeGreaterThanOrEqual(0);
  expect(proveDead).toBeGreaterThan(caution);
  expect(earths).toBeGreaterThan(proveDead);

  // "Show the lookup": the session's transcript has the memory__recall row.
  const session = await chat.session({ until: /tool calls/i });
  expect(session).toMatch(/memory__recall\s+Done/);
});
