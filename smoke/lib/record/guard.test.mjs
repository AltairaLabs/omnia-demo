import { test } from "node:test";
import assert from "node:assert/strict";
import { isInstallLevel } from "./guard.mjs";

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
