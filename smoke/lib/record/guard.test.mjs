import { test } from "node:test";
import assert from "node:assert/strict";
import { guardCoreClip, isInstallLevel } from "./guard.mjs";

test("install-level paths", () => {
  for (const p of ["/login", "/workspaces", "/workspaces/abc", "/support/x", "/settings"]) {
    assert.equal(isInstallLevel(p), true, p);
  }
});

test("workspace-level paths", () => {
  for (const p of ["/settings/x", "/costs", "/console", "/", "/workspacesx"]) {
    assert.equal(isInstallLevel(p), false, p);
  }
});

// Drive guardCoreClip with a fake page that navigates its main frame once.
function visit(title, pathname, options) {
  const frame = { url: () => `https://x.test${pathname}` };
  let handler;
  const page = { mainFrame: () => frame, on: (_event, h) => (handler = h) };
  const assertClean = guardCoreClip(page, { title }, options);
  if (handler) handler(frame);
  return assertClean;
}

test("a C clip on /workspaces/settings fails", () => {
  assert.throws(visit("C4 x", "/workspaces/settings"), /install-level path \/workspaces\/settings/);
});

test("a C clip with brand install may visit /workspaces/settings", () => {
  assert.doesNotThrow(visit("C4 x", "/workspaces/settings", { brand: "install" }));
});

test("a P clip is never guarded", () => {
  assert.doesNotThrow(visit("P1 x", "/workspaces"));
});
