// C3 isolation, the operator's view of a tenant: Larkmere's Topology under the
// Larkmere brand, then the header gear to Workspace Settings, which is an
// install-level page and wears the Halvern Cloud brand ({ brand: "install" }
// switches the core-clip guard off). This build's Workspace Settings shows the
// namespace, the per-workspace service accounts and the NetworkPolicyReady
// condition; it does not show cloud identity, Redis or a budget for Larkmere,
// so the clip claims none of them.
import { expect } from "@playwright/test";
import { clip } from "../lib/record/clip.mjs";

clip(
  "C3",
  "Isolation",
  async ({ page, highlight, glide }) => {
    await page.goto("/console");
    const switcher = page.getByRole("button", { name: /\s(owner|editor|viewer)$/i }).first();
    await expect(switcher).toBeVisible({ timeout: 30_000 });
    await glide(switcher);
    await switcher.click();
    const item = page.getByRole("menuitem", { name: /^Larkmere Mutual/ });
    await expect(item).toBeVisible();
    await glide(item);
    await item.click();
    const logo = page.getByRole("img", { name: "Larkmere Mutual", exact: true });
    await expect(logo).toBeVisible({ timeout: 30_000 });

    const topology = page.getByRole("link", { name: "Topology", exact: true });
    await glide(topology);
    await topology.click();
    await expect(page.getByRole("heading", { name: "Topology", exact: true })).toBeVisible({ timeout: 30_000 });
    await highlight(logo, 2000);
    // Filter to the agents: the full graph is too small to read, the three
    // agent nodes are not. Fit the view so the labels are legible.
    const filter = page.getByRole("button", { name: /^Agent\s*3$/i });
    await expect(filter).toBeVisible({ timeout: 30_000 });
    await glide(filter);
    await filter.click();
    const fit = page.getByRole("button", { name: "Fit View" });
    await glide(fit);
    await fit.click();
    const node = page.getByText("pii-chat", { exact: true }).first();
    await expect(node).toBeVisible({ timeout: 30_000 });
    await glide(node);
    await highlight(node, 2500);

    // Workspace Settings: the install brand takes over.
    const gear = page.getByTestId("workspace-settings-gear");
    await glide(gear);
    await gear.click();
    const install = page.getByRole("img", { name: "Halvern Cloud", exact: true });
    await expect(install).toBeVisible({ timeout: 30_000 });
    await expect(page.getByRole("img", { name: "Larkmere Mutual", exact: true })).toHaveCount(0);
    await highlight(install, 2000);

    const namespace = page.getByText("larkmere-mutual", { exact: true }).first();
    await expect(namespace).toBeVisible({ timeout: 30_000 });
    await glide(namespace);
    await highlight(namespace, 2500);

    const accounts = page.getByText("workspace-larkmere-mutual-owner-sa", { exact: true });
    await expect(accounts).toBeVisible();
    await accounts.scrollIntoViewIfNeeded();
    await glide(accounts);
    await highlight(accounts, 2500);

    // The condition is on the second page of the conditions table.
    const next = page.getByRole("button", { name: "Next" });
    await next.scrollIntoViewIfNeeded();
    await glide(next);
    await next.click();
    const policy = page.getByRole("row", { name: /NetworkPolicyReady/ });
    await expect(policy).toBeVisible({ timeout: 30_000 });
    await expect(policy).toContainText("True");
    await expect(policy).toContainText("NetworkPolicy is ready");
    await policy.scrollIntoViewIfNeeded();
    await glide(policy);
    await highlight(policy, 4000);
  },
  { brand: "install" },
);
