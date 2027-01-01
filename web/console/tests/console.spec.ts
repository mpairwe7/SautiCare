import AxeBuilder from "@axe-core/playwright";
import { expect, test } from "@playwright/test";

test("coordinator console end-to-end flows, multi-role RBAC, DPPA §23 breach closure, and WCAG 2.2 AA audit", async ({
  page,
}) => {
  const runStamp = `${Date.now()}`;
  // Letters and digits: 9 digits in a row would read as a telephone number.
  const subjectRef = `SUBJ-E2E-${Date.now().toString(36)}`;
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

  // Each irreversible step asks once more, in an alert dialog.
  const confirm = async (action: string) => {
    const dialog = page.getByRole("alertdialog");
    await dialog.getByRole("button", { name: action, exact: true }).click();
    await expect(dialog).toBeHidden();
  };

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
  await expect(page.getByText("Live stream", { exact: true })).toBeVisible();
  await expect(page.getByRole("heading", { name: "Zone & facility map" })).toBeVisible();
  await expect(page.getByLabel("Search incidents")).toBeVisible();

  const boardAxe = await new AxeBuilder({ page })
    .withTags(["wcag2a", "wcag2aa", "wcag22aa"])
    .analyze();
  expect(
    boardAxe.violations.filter((v) => v.impact === "serious" || v.impact === "critical"),
  ).toEqual([]);
  await page.screenshot({ path: "test-results/02-board.png", fullPage: true });

  await page.getByRole("link", { name: /Tasks & Tool 4/i }).click();
  await expect(page.getByText(/Tool 4 clinical status: pending/i)).toBeVisible();
  await expect(page.getByRole("heading", { name: "Location callbacks needed" })).toBeVisible();

  const openCallbackBtn = page.getByRole("button", { name: /^Open incident/ }).first();
  if ((await openCallbackBtn.count()) > 0) {
    await openCallbackBtn.click();
    const drawer = page.getByRole("dialog", { name: /^Incident details/ });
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
  await expect(page.getByText(subjectRef, { exact: true })).toBeVisible();

  await page.getByLabel(/Coded summary/i).fill(breachCode);
  await page.getByRole("button", { name: "Log breach" }).click();
  const breachCard = page.getByRole("listitem").filter({ hasText: breachCode });
  await expect(breachCard).toBeVisible();
  await expect(breachCard.getByText(breachCode, { exact: true })).toBeVisible();
  await breachCard.getByLabel(`PDPO Form 7 ref for ${breachCode}`).fill(form7Ref);
  await breachCard.getByRole("button", { name: "Advance to contained" }).click();
  await confirm("Move to contained");
  await breachCard.getByRole("button", { name: "Advance to notified authority" }).click();
  await confirm("Move to notified authority");
  const closeDirect = breachCard.getByRole("button", { name: "Close (PDPO no subject notice)" });
  await expect(closeDirect).toBeVisible();
  await closeDirect.click();
  await confirm("Close breach");
  await expect(breachCard.getByText(`Form 7: ${form7Ref}`)).toBeVisible();
  await expect(breachCard.getByText("PDPO directed no subject notice")).toBeVisible();
  await page.screenshot({ path: "test-results/03-tasks.png", fullPage: true });

  await page.getByRole("link", { name: /^912/ }).click();
  await expect(page.getByRole("heading", { name: "What 912 has answered" })).toBeVisible();
  await expect(page.getByText(/This console is not connected to the 912 link/)).toBeVisible();

  await page.getByRole("link", { name: "Responders" }).click();
  await expect(page.getByRole("heading", { name: "Responder registry" })).toBeVisible();

  await page.getByRole("link", { name: "Audit & Control" }).click();
  await expect(page.getByRole("heading", { name: /Dispatch control/i })).toBeVisible();
  await expect(page.getByRole("button", { name: /Suspend dispatch/i })).toBeVisible();

  await page.getByRole("link", { name: "Reliability" }).click();
  await expect(page.getByRole("heading", { name: "Start gates" })).toBeVisible();
  await expect(page.getByText("pending")).toBeVisible();
  await expect(page.getByRole("heading", { name: "Operational reliability" })).toBeVisible();
  await expect(page.getByText(/No modelled health impact/i)).toBeVisible();

  await page.getByRole("link", { name: "MoH & Financing" }).click();
  await expect(page.getByRole("heading", { name: "Start gates" })).toBeVisible();
  await expect(page.getByRole("heading", { name: /MoH Strategic Plan II/i })).toBeVisible();
  await page.screenshot({ path: "test-results/04-reports.png", fullPage: true });

  await page.getByRole("button", { name: "Sign out" }).click();
  await expect(page.getByRole("heading", { name: "Sauti Dispatch" })).toBeVisible();
  await page.getByRole("button", { name: /Read-only observer/i }).click();
  await expect(page.getByText("Live stream", { exact: true })).toBeVisible();

  await page.getByRole("link", { name: "Audit & Control" }).click();
  await expect(page.getByText(/Reveal audit entries are restricted/i)).toBeVisible();
  await expect(page.getByRole("button", { name: /Suspend dispatch/i })).toHaveCount(0);

  await page.getByRole("link", { name: /Tasks & Tool 4/i }).click();
  await expect(page.getByRole("button", { name: "Open DSR" })).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Log breach" })).toHaveCount(0);

  await page.getByRole("link", { name: "Reliability" }).click();
  await expect(page.getByRole("heading", { name: "Start gates" })).toBeVisible();
  await expect(page.getByRole("heading", { name: "Operational reliability" })).toBeVisible();
  await expect(
    page.getByText(/restricted to Coordinator, DPO, PI, and Medical Director/i),
  ).toBeVisible();
  await expect(page.getByRole("link", { name: "MoH & Financing" })).toHaveCount(0);

  expect(externalRequests).toEqual([]);
});
