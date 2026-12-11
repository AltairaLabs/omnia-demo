// C5 template gallery: a new Arena project from the iot-maintenance-demo
// template, filled in for Wrenmoor Energy, rendered into 33 files in a hosted
// project. This clip stops at the file tree: on this build the template
// project cannot be run (its config names the provider groups judge, selfplay
// and mock-selfplay with no deploy.config bindings, and one of its mock files
// fails to compile), so there is no result to show. See the task 10 report.
// The form opens prefilled with the template's own defaults (acme-corp, ACME
// Corporation); the clip replaces them, and does not hide that it does.
// The project is deleted in afterAll so a re-record starts clean.
import { test, expect } from "@playwright/test";
import { clip } from "../lib/record/clip.mjs";
import { authFile } from "../lib/env.mjs";

let created = false;
const name = `iot-maintenance-demo-${Date.now()}`;

test.afterAll(async ({ browser, baseURL }) => {
  if (!created) return;
  const context = await browser.newContext({ baseURL, storageState: authFile });
  try {
    const page = await context.newPage();
    page.setDefaultTimeout(30_000);
    // The editor URL carries the project's name, not its id: open it from the list.
    await page.goto("/projects?workspace=halvern-partners");
    await page.getByText(name, { exact: true }).first().click();
    await page.getByRole("link", { name: "Edit" }).click();
    await page.getByTitle("Delete Project").click();
    await page.getByRole("button", { name: "Delete", exact: true }).click();
    await expect(page.getByText("That project could not be opened")).toBeVisible({ timeout: 30_000 });
  } finally {
    await context.close();
  }
});

clip("C5", "Template gallery", async ({ page, highlight, glide }) => {
  // Start in Wrenmoor so the switcher lists Halvern Partners (the current workspace is not listed).
  await page.goto("/console?workspace=wrenmoor-energy");
  const switcher = page.getByRole("button", { name: /\s(owner|editor|viewer)$/i }).first();
  await expect(switcher).toBeVisible({ timeout: 30_000 });
  await glide(switcher);
  await switcher.click();
  const item = page.getByRole("menuitem", { name: /^Halvern Partners Legaltech/ });
  await expect(item).toBeVisible();
  await glide(item);
  await item.click();

  const projects = page.getByRole("link", { name: "Projects", exact: true });
  await glide(projects);
  await projects.click();
  const create = page.getByText("New project", { exact: true }).first();
  await expect(create).toBeVisible({ timeout: 30_000 });
  await glide(create);
  await create.click();

  // The gallery: the template comes from the promptkit-templates registry.
  const card = page.getByText("Iot maintenance demo", { exact: true });
  await expect(card).toBeVisible({ timeout: 30_000 });
  await glide(card);
  await highlight(card, 2500);
  await card.click();

  // Values: the template asks for a customer id and name.
  const projectName = page.getByRole("textbox").first();
  await expect(projectName).toHaveValue("iot-maintenance-demo", { timeout: 30_000 });
  await glide(projectName);
  await projectName.fill(name);
  const customerId = page.getByLabel("customer_id");
  await glide(customerId);
  await customerId.fill("wrenmoor-energy");
  const customerName = page.getByLabel("customer_name");
  await glide(customerName);
  await customerName.fill("Wrenmoor Energy");
  const assistant = page.getByLabel("openai_model");
  await glide(assistant);
  await assistant.selectOption({ label: "llm-mini · gpt-5.4-mini" });
  const judge = page.getByLabel("judge_model");
  await glide(judge);
  await judge.selectOption({ label: "llm-long · gpt-4o" });
  await highlight(customerName, 2500);
  const next = page.getByRole("button", { name: "Next" });
  await glide(next);
  await next.click();

  // Review: what the render will write, before anything is created.
  const files = page.getByText("33 files", { exact: true }).first();
  await expect(files).toBeVisible({ timeout: 30_000 });
  await glide(files);
  await highlight(files, 3000);
  const vars = page.getByText("customer_name: Wrenmoor Energy");
  await vars.scrollIntoViewIfNeeded();
  await expect(vars).toBeVisible();
  await glide(vars);
  await highlight(vars, 3500);
  const createProject = page.getByRole("button", { name: "Create project" });
  await createProject.scrollIntoViewIfNeeded();
  await glide(createProject);
  await createProject.click();
  created = true;

  // The new project opens in the editor with the template's files.
  await page.waitForURL(/\/projects\/(edit|detail)\?name=/, { timeout: 120_000 });
  const config = page.getByText("config.arena.yaml", { exact: true }).first();
  await expect(config).toBeVisible({ timeout: 60_000 });
  const tools = page.getByText("tools", { exact: true }).first();
  await expect(tools).toBeVisible();
  await glide(tools);
  await highlight(tools, 2500);
  await glide(config);
  await highlight(config, 3000);
});
