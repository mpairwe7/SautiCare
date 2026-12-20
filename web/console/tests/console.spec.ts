import AxeBuilder from "@axe-core/playwright";
import { expect, test } from "@playwright/test";

test("coordinator console end-to-end flows and WCAG 2.2 AA audit", async ({ page }) => {
  const externalRequests: string[] = [];
  page.on("request", (req) => {
    const url = req.url();
    if (
      url.startsWith("http") &&
      !url.startsWith("http://127.0.0.1") &&
      !url.startsWith("http://localhost")
    ) {
      externalRequests.push(url);
    }
  });

  await page.goto("/");
  await expect(page.getByRole("heading", { name: "Sauti Dispatch" })).toBeVisible();

  const loginAxe = await new AxeBuilder({ page })
    .withTags(["wcag2a", "wcag2aa", "wcag22aa"])
    .analyze();
  expect(
    loginAxe.violations.filter((v) => v.impact === "serious" || v.impact === "critical"),
  ).toEqual([]);
  await page.screenshot({ path: "test-results/01-login.png", fullPage: true });

  await page.getByRole("button", { name: /Coordinator/i }).click();
  await expect(page.getByText("Live stream")).toBeVisible();
  await expect(page.getByRole("heading", { name: "Zone & facility map" })).toBeVisible();

  const boardAxe = await new AxeBuilder({ page })
    .withTags(["wcag2a", "wcag2aa", "wcag22aa"])
    .analyze();
  expect(
    boardAxe.violations.filter((v) => v.impact === "serious" || v.impact === "critical"),
  ).toEqual([]);
  await page.screenshot({ path: "test-results/02-board.png", fullPage: true });

  // Open Tasks & Tool 4 tab and check DSR + Breach forms.
  await page.getByRole("button", { name: /Tasks & Tool 4/i }).click();
  await expect(page.getByText(/Tool 4 clinical status: pending/i)).toBeVisible();
  await page.getByLabel(/Opaque subject ref/i).fill("SUBJ-E2E-001");
  await page.getByRole("button", { name: "Open DSR" }).click();
  await expect(page.getByText(/SUBJ-E2E-001/)).toBeVisible();
  await page.screenshot({ path: "test-results/03-tasks.png", fullPage: true });

  // Check Responders tab.
  await page.getByRole("button", { name: "Responders" }).click();
  await expect(page.getByRole("heading", { name: "Responder registry" })).toBeVisible();

  // Check Audit & Control tab.
  await page.getByRole("button", { name: "Audit & Control" }).click();
  await expect(page.getByRole("heading", { name: /Dispatch control/i })).toBeVisible();

  // Check MoH & Financing tab.
  await page.getByRole("button", { name: "MoH & Financing" }).click();
  await expect(page.getByRole("heading", { name: /MoH Strategic Plan II/i })).toBeVisible();
  await page.screenshot({ path: "test-results/04-reports.png", fullPage: true });

  expect(externalRequests).toEqual([]);
});
