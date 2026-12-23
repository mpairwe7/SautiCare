import AxeBuilder from "@axe-core/playwright";
import { expect, test } from "@playwright/test";

test("coordinator console end-to-end flows, multi-role RBAC, DPPA §23 breach closure, and WCAG 2.2 AA audit", async ({
  page,
}) => {
  const runStamp = `${Date.now()}`;
  const subjectRef = `SUBJ-E2E-${runStamp}`;
  const breachCode = `BR-E2E-${runStamp}`;
  const form7Ref = `PDPO-F7-${runStamp}`;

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
  await expect(page.getByLabel("Search incidents")).toBeVisible();

  const boardAxe = await new AxeBuilder({ page })
    .withTags(["wcag2a", "wcag2aa", "wcag22aa"])
    .analyze();
  expect(
    boardAxe.violations.filter((v) => v.impact === "serious" || v.impact === "critical"),
  ).toEqual([]);
  await page.screenshot({ path: "test-results/02-board.png", fullPage: true });

  await page.getByRole("button", { name: /Tasks & Tool 4/i }).click();
  await expect(page.getByText(/Tool 4 clinical status: pending/i)).toBeVisible();
  await expect(page.getByRole("heading", { name: "Location callbacks needed" })).toBeVisible();

  const openCallbackBtn = page.getByRole("button", { name: "Open incident" }).first();
  if ((await openCallbackBtn.count()) > 0) {
    await openCallbackBtn.click();
    const drawer = page.getByRole("dialog", { name: "Incident details" });
    await expect(drawer).toBeVisible();
    await drawer.getByRole("button", { name: "Reveal caller phone" }).click();
    const revealDlg = page.getByRole("dialog", { name: "Audited caller reveal" });
    await expect(revealDlg).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(revealDlg).toBeHidden();
    await expect(drawer).toBeVisible();
    await drawer.getByRole("button", { name: "Close incident details" }).click();
    await expect(drawer).toBeHidden();
  }

  await page.getByLabel(/Opaque subject ref/i).fill(subjectRef);
  await page.getByRole("button", { name: "Open DSR" }).click();
  await expect(page.getByText(subjectRef)).toBeVisible();

  await page.getByLabel(/Coded summary/i).fill(breachCode);
  await page.getByRole("button", { name: "Log breach" }).click();
  const breachCard = page.locator("div.rounded-lg.border").filter({ hasText: breachCode });
  await expect(breachCard).toBeVisible();
  await expect(breachCard.getByText(breachCode)).toBeVisible();
  await breachCard.getByLabel(`PDPO Form 7 ref for ${breachCode}`).fill(form7Ref);
  await breachCard.getByRole("button", { name: "Advance to contained" }).click();
  await expect(
    breachCard.getByRole("button", { name: "Advance to notified_authority" }),
  ).toBeVisible();
  await breachCard.getByRole("button", { name: "Advance to notified_authority" }).click();
  const closeDirect = breachCard.getByRole("button", { name: "Close (PDPO no subject notice)" });
  await expect(closeDirect).toBeVisible();
  await closeDirect.click();
  await expect(breachCard.getByText(`Form 7: ${form7Ref}`)).toBeVisible();
  await expect(breachCard.getByText("directed_no_notify")).toBeVisible();
  await page.screenshot({ path: "test-results/03-tasks.png", fullPage: true });

  await page.getByRole("button", { name: "Responders" }).click();
  await expect(page.getByRole("heading", { name: "Responder registry" })).toBeVisible();

  await page.getByRole("button", { name: "Audit & Control" }).click();
  await expect(page.getByRole("heading", { name: /Dispatch control/i })).toBeVisible();
  await expect(page.getByRole("button", { name: /Suspend dispatch/i })).toBeVisible();

  await page.getByRole("button", { name: "Reliability" }).click();
  await expect(page.getByRole("heading", { name: "Operational reliability" })).toBeVisible();
  await expect(page.getByText(/No modelled health impact/i)).toBeVisible();

  await page.getByRole("button", { name: "MoH & Financing" }).click();
  await expect(page.getByRole("heading", { name: /MoH Strategic Plan II/i })).toBeVisible();
  await page.screenshot({ path: "test-results/04-reports.png", fullPage: true });

  await page.getByRole("button", { name: "Sign out" }).click();
  await expect(page.getByRole("heading", { name: "Sauti Dispatch" })).toBeVisible();
  await page.getByRole("button", { name: /Read-only observer/i }).click();
  await expect(page.getByText("Live stream")).toBeVisible();

  await page.getByRole("button", { name: "Audit & Control" }).click();
  await expect(page.getByText(/Reveal audit entries are restricted/i)).toBeVisible();
  await expect(page.getByRole("button", { name: /Suspend dispatch/i })).toHaveCount(0);

  await page.getByRole("button", { name: /Tasks & Tool 4/i }).click();
  await expect(page.getByRole("button", { name: "Open DSR" })).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Log breach" })).toHaveCount(0);

  await page.getByRole("button", { name: "Reliability" }).click();
  await expect(page.getByRole("heading", { name: "Operational reliability" })).toBeVisible();
  await expect(
    page.getByText(/restricted to Coordinator, DPO, PI, and Medical Director/i),
  ).toBeVisible();
  await expect(page.getByRole("button", { name: "MoH & Financing" })).toHaveCount(0);

  expect(externalRequests).toEqual([]);
});
