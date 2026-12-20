// @vitest-environment jsdom
import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError } from "@connectrpc/connect";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  BoardSnapshotSchema,
  BreachRecordSchema,
  DispatchControlStateSchema,
  IncidentDetailSchema,
  IncidentSummarySchema,
  ListTasksResponseSchema,
  LocationCallbackTaskSchema,
  RevealReason,
} from "../gen/sauti/v1/console_pb";
import type { ConsoleRole } from "../lib/auth";
import { AuditView } from "./AuditView";
import { IncidentDrawer } from "./IncidentDrawer";
import { RevealDialog } from "./RevealDialog";
import { TasksView } from "./TasksView";

const mocks = vi.hoisted(() => ({
  revealCallerPhone: vi.fn(),
  getIncident: vi.fn(),
  listTasks: vi.fn(),
  updateBreachStage: vi.fn(),
  listControlLog: vi.fn(),
  listRevealLog: vi.fn(),
  suspendDispatch: vi.fn(),
  resumeDispatch: vi.fn(),
}));

vi.mock("../lib/client", () => ({
  consoleClient: {
    revealCallerPhone: mocks.revealCallerPhone,
    getIncident: mocks.getIncident,
    listTasks: mocks.listTasks,
    updateBreachStage: mocks.updateBreachStage,
    listControlLog: mocks.listControlLog,
    listRevealLog: mocks.listRevealLog,
    suspendDispatch: mocks.suspendDispatch,
    resumeDispatch: mocks.resumeDispatch,
  },
}));

function installDialogPolyfill() {
  if (!HTMLDialogElement.prototype.showModal) {
    HTMLDialogElement.prototype.showModal = function showModal() {
      this.setAttribute("open", "");
    };
  }
  if (!HTMLDialogElement.prototype.close) {
    HTMLDialogElement.prototype.close = function close() {
      this.removeAttribute("open");
    };
  }
}

function withQuery(node: ReactNode) {
  const qc = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return <QueryClientProvider client={qc}>{node}</QueryClientProvider>;
}

async function flush() {
  await act(async () => {
    await new Promise((r) => setTimeout(r, 0));
  });
}

describe("Console component safety & workflow guarantees", () => {
  let container: HTMLDivElement;
  let root: Root;

  beforeEach(() => {
    (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
    installDialogPolyfill();
    container = document.createElement("div");
    document.body.appendChild(container);
    root = createRoot(container);
    for (const fn of Object.values(mocks)) fn.mockReset();
  });

  afterEach(async () => {
    await act(async () => {
      root.unmount();
    });
    container.remove();
    vi.useRealTimers();
  });

  it("RevealDialog auto-clears revealed phone after TTL and prompts SSO on step-up error", async () => {
    vi.useFakeTimers();
    mocks.revealCallerPhone.mockResolvedValueOnce({
      incidentId: "inc-1",
      phoneE164: "+256771000123",
      ttlSeconds: 5,
    });

    await act(async () => {
      root.render(
        <RevealDialog open={true} incidentId="inc-1" reference="SD-1001" onClose={() => {}} />,
      );
    });

    const revealBtn = Array.from(container.querySelectorAll("button")).find((b) =>
      b.textContent?.includes("Log & reveal"),
    );
    expect(revealBtn?.disabled).toBe(true);

    const radio = container.querySelector<HTMLInputElement>(
      `input[type="radio"][value="${RevealReason.CALLBACK}"]`,
    );
    await act(async () => {
      radio?.click();
    });
    expect(revealBtn?.disabled).toBe(false);

    await act(async () => {
      revealBtn?.click();
      await Promise.resolve();
    });
    expect(container.textContent).toContain("+256771000123");

    await act(async () => {
      vi.advanceTimersByTime(6_000);
    });
    expect(container.textContent).not.toContain("+256771000123");

    mocks.revealCallerPhone.mockRejectedValueOnce(
      new ConnectError("recent authentication required", Code.FailedPrecondition),
    );
    const radio2 = container.querySelector<HTMLInputElement>(
      `input[type="radio"][value="${RevealReason.CALLBACK}"]`,
    );
    const revealBtn2 = Array.from(container.querySelectorAll("button")).find((b) =>
      b.textContent?.includes("Log & reveal"),
    );
    await act(async () => {
      radio2?.click();
    });
    await act(async () => {
      revealBtn2?.click();
      await Promise.resolve();
    });
    const link = container.querySelector<HTMLAnchorElement>('a[href="/auth/login?step_up=1"]');
    expect(link?.textContent).toContain("Re-authenticate via SSO");
  });

  it("IncidentDrawer keeps parent drawer open when nested RevealDialog cancels on Escape", async () => {
    const onClose = vi.fn();
    const coordRole: ConsoleRole = "coordinator";
    mocks.getIncident.mockResolvedValue({
      detail: create(IncidentDetailSchema, {
        incident: create(IncidentSummarySchema, {
          id: "inc-42",
          reference: "SD-2042",
          severity: "red",
          state: "awaiting_dispatch",
          channel: "voice",
          ward: "Bwaise",
          landmark: "Market",
          locationQuality: "named",
          t1: timestampFromDate(new Date("2026-12-20T09:00:00Z")),
        }),
      }),
    });

    await act(async () => {
      root.render(
        withQuery(
          <IncidentDrawer
            incidentId="inc-42"
            role={coordRole}
            onClose={onClose}
            onMutated={() => {}}
          />,
        ),
      );
    });
    await flush();

    const openReveal = Array.from(container.querySelectorAll("button")).find((b) =>
      b.textContent?.includes("Reveal caller phone"),
    );
    expect(openReveal).toBeTruthy();

    await act(async () => {
      openReveal?.click();
    });

    const dialogs = container.querySelectorAll("dialog");
    expect(dialogs.length).toBe(2);
    const nestedRevealDialog = dialogs[1];
    expect(nestedRevealDialog?.hasAttribute("open")).toBe(true);

    await act(async () => {
      nestedRevealDialog?.dispatchEvent(new Event("cancel", { cancelable: true, bubbles: false }));
    });

    expect(onClose).not.toHaveBeenCalled();
    expect(nestedRevealDialog?.hasAttribute("open")).toBe(false);
  });

  it("TasksView displays location callbacks and supports DPPA §23 direct breach closure", async () => {
    const now = new Date("2026-12-20T10:00:00Z");
    mocks.listTasks.mockResolvedValue(
      create(ListTasksResponseSchema, {
        locationCallbacks: [
          create(LocationCallbackTaskSchema, {
            incidentId: "inc-loc-1",
            reference: "SD-9001",
            severity: "red",
            t1: timestampFromDate(now),
          }),
        ],
        breaches: [
          create(BreachRecordSchema, {
            id: "br-1",
            summaryCode: "BR-2026-001",
            severity: "high",
            status: "notified_authority",
            due24h: timestampFromDate(new Date(now.getTime() + 86_400_000)),
            due48h: timestampFromDate(new Date(now.getTime() + 172_800_000)),
            due72h: timestampFromDate(new Date(now.getTime() + 259_200_000)),
            due7d: timestampFromDate(new Date(now.getTime() + 604_800_000)),
            pdpoForm7Ref: "PDPO-F7-2026-01",
            subjectNoticeDirective: "pending_pdpo",
          }),
        ],
      }),
    );
    mocks.updateBreachStage.mockResolvedValue({});

    const dpoRole: ConsoleRole = "dpo";
    await act(async () => {
      root.render(withQuery(<TasksView role={dpoRole} onMutated={() => {}} />));
    });
    await flush();

    expect(container.textContent).toContain("Location callbacks needed");
    expect(container.textContent).toContain("SD-9001");
    expect(container.textContent).toContain("Form 7: PDPO-F7-2026-01");

    const closeDirectBtn = Array.from(container.querySelectorAll("button")).find((b) =>
      b.textContent?.includes("Close (PDPO no subject notice)"),
    );
    expect(closeDirectBtn).toBeTruthy();

    await act(async () => {
      closeDirectBtn?.click();
      await Promise.resolve();
    });

    expect(mocks.updateBreachStage).toHaveBeenCalledWith({
      id: "br-1",
      status: "closed",
      pdpoForm7Ref: "PDPO-F7-2026-01",
      subjectNoticeDirective: "directed_no_notify",
    });
  });

  it("AuditView disables dispatch toggle when snapshot unavailable and surfaces SSO link on step-up", async () => {
    mocks.listControlLog.mockResolvedValue({ entries: [] });
    mocks.listRevealLog.mockResolvedValue({ entries: [] });

    const observerRole: ConsoleRole = "readonly_observer";
    const coordRole: ConsoleRole = "coordinator";
    await act(async () => {
      root.render(
        withQuery(<AuditView snapshot={null} role={observerRole} onMutated={async () => {}} />),
      );
      await Promise.resolve();
    });

    expect(container.textContent).toContain("Unavailable");
    expect(mocks.listRevealLog).not.toHaveBeenCalled();

    mocks.suspendDispatch.mockRejectedValueOnce(
      new ConnectError("recent authentication required", Code.FailedPrecondition),
    );
    const snap = create(BoardSnapshotSchema, {
      control: create(DispatchControlStateSchema, { suspended: false }),
    });
    await act(async () => {
      root.render(
        withQuery(<AuditView snapshot={snap} role={coordRole} onMutated={async () => {}} />),
      );
      await Promise.resolve();
    });

    const input = container.querySelector<HTMLInputElement>(
      'input[aria-label="Dispatch control reason"]',
    );
    const form = container.querySelector("form");
    expect(input).toBeTruthy();
    await act(async () => {
      const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")?.set;
      setter?.call(input, "drill");
      input?.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await act(async () => {
      form?.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
      await Promise.resolve();
    });

    const ssoLink = container.querySelector<HTMLAnchorElement>('a[href="/auth/login?step_up=1"]');
    expect(ssoLink?.textContent).toContain("Re-authenticate via SSO");
  });
});
