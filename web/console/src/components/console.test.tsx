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
  GetGazetteerResponseSchema,
  IncidentDetailSchema,
  IncidentSummarySchema,
  ListTasksResponseSchema,
  LocationCallbackTaskSchema,
  RevealReason,
} from "../gen/sauti/v1/console_pb";
import type { ConsoleRole } from "../lib/auth";
import { AuditView } from "./AuditView";
import { BoardView } from "./BoardView";
import { FacilityMap } from "./FacilityMap";
import { IncidentDrawer } from "./IncidentDrawer";
import { ObservabilityView } from "./ObservabilityView";
import { RevealDialog } from "./RevealDialog";
import { TasksView } from "./TasksView";

const mocks = vi.hoisted(() => ({
  revealCallerPhone: vi.fn(),
  getIncident: vi.fn(),
  getGazetteer: vi.fn(),
  listTasks: vi.fn(),
  updateBreachStage: vi.fn(),
  listControlLog: vi.fn(),
  listRevealLog: vi.fn(),
  suspendDispatch: vi.fn(),
  resumeDispatch: vi.fn(),
  closeIncident: vi.fn(),
}));

vi.mock("../lib/client", () => ({
  consoleClient: {
    revealCallerPhone: mocks.revealCallerPhone,
    getIncident: mocks.getIncident,
    getGazetteer: mocks.getGazetteer,
    listTasks: mocks.listTasks,
    updateBreachStage: mocks.updateBreachStage,
    listControlLog: mocks.listControlLog,
    listRevealLog: mocks.listRevealLog,
    suspendDispatch: mocks.suspendDispatch,
    resumeDispatch: mocks.resumeDispatch,
    closeIncident: mocks.closeIncident,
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

    const closeBtn = Array.from(container.querySelectorAll("button")).find((b) =>
      b.textContent?.includes("Close incident"),
    );
    expect(closeBtn).toBeTruthy();
  });

  it("IncidentDrawer hides Close incident for a read-only observer", async () => {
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
    const observerRole: ConsoleRole = "readonly_observer";
    await act(async () => {
      root.render(
        withQuery(
          <IncidentDrawer
            incidentId="inc-42"
            role={observerRole}
            onClose={() => {}}
            onMutated={() => {}}
          />,
        ),
      );
    });
    await flush();
    const closeBtn = Array.from(container.querySelectorAll("button")).find((b) =>
      b.textContent?.includes("Close incident"),
    );
    expect(closeBtn).toBeUndefined();
    expect(container.textContent).not.toContain("Reveal caller phone");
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
            dueImmediate: timestampFromDate(now),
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

  it("BoardView distinguishes an empty queue from a filter miss", async () => {
    mocks.getGazetteer.mockResolvedValue(create(GetGazetteerResponseSchema, {}));
    const empty = create(BoardSnapshotSchema, { incidents: [] });
    const coordRole: ConsoleRole = "coordinator";
    await act(async () => {
      root.render(
        withQuery(
          <BoardView
            snapshot={empty}
            role={coordRole}
            includeTerminal={false}
            onToggleTerminal={() => {}}
            onRefresh={async () => {}}
          />,
        ),
      );
      await Promise.resolve();
    });
    expect(container.textContent).toContain("No incidents yet.");
    expect(container.textContent).not.toContain("No incidents match the current filter.");

    const search = container.querySelector<HTMLInputElement>(
      'input[aria-label="Search incidents"]',
    );
    await act(async () => {
      const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")?.set;
      setter?.call(search, "no-such-ref");
      search?.dispatchEvent(new Event("input", { bubbles: true }));
    });
    expect(container.textContent).toContain("No incidents match the current filter.");
  });

  it("TasksView hides queues the signed-in role cannot list", async () => {
    mocks.listTasks.mockResolvedValue(
      create(ListTasksResponseSchema, {
        followUps: [],
        dsrs: [],
        breaches: [],
      }),
    );
    const observerRole: ConsoleRole = "readonly_observer";
    await act(async () => {
      root.render(withQuery(<TasksView role={observerRole} onMutated={() => {}} />));
    });
    await flush();
    expect(container.textContent).toContain("Location callbacks needed");
    expect(container.textContent).not.toContain("Tool 4 follow-up queue");
    expect(container.textContent).not.toContain("Data-Subject Requests");
    expect(container.textContent).not.toContain("Breach register");

    const piRole: ConsoleRole = "pi";
    await act(async () => {
      root.render(withQuery(<TasksView role={piRole} onMutated={() => {}} />));
    });
    await flush();
    expect(container.textContent).toContain("Tool 4 follow-up queue");
    expect(container.textContent).toContain("Data-Subject Requests");
    expect(container.textContent).not.toContain("Breach register");
    expect(container.textContent).not.toContain("Open DSR");
    expect(container.textContent).not.toContain("Log breach");
  });

  it("FacilityMap says when no gazetteer is loaded", async () => {
    await act(async () => {
      root.render(
        <FacilityMap
          gazetteer={create(GetGazetteerResponseSchema, {})}
          incidents={[]}
          onSelectIncident={() => {}}
        />,
      );
    });
    expect(container.textContent).toContain("No gazetteer loaded");
    expect(container.textContent).not.toContain("Gazetteer ()");
  });

  it("FacilityMap renders ward and facility names at the 16px floor", async () => {
    const gazetteer = create(GetGazetteerResponseSchema, {
      version: "placeholder-test",
      status: "placeholder",
      wards: [{ id: "w1", nameEn: "Test Ward 1", centreCol: 2, centreRow: 3 }],
      facilities: [
        {
          id: "f1",
          nameEn: "Test Clinic 3",
          zoneCol: 4,
          zoneRow: 5,
          lon: 32.58,
          lat: 0.35,
          forwardingEnabled: true,
        },
      ],
    });
    await act(async () => {
      root.render(<FacilityMap gazetteer={gazetteer} incidents={[]} onSelectIncident={() => {}} />);
    });
    expect(container.textContent).toContain("Wards and facilities");
    expect(container.textContent).toContain("Test Ward 1");
    expect(container.textContent).toContain("Test Clinic 3");
    expect(container.querySelector("svg text")).toBeNull();
    const names = container.querySelector("h3 + ul");
    expect(names?.className).toContain("text-base");
  });

  it("ObservabilityView hides security counters from readonly_observer", async () => {
    const fetchMock = vi.fn().mockResolvedValue({
      ok: true,
      json: async () => ({
        observed_only: true,
        modelled_health_impact: false,
        audit_pipeline_separate: true,
        console: {
          rpc_requests: 4,
          rpc_errors: 0,
          http_requests: 4,
          http_errors: 0,
          active_streams: 1,
          http_inflight: 0,
        },
      }),
    });
    vi.stubGlobal("fetch", fetchMock);
    const snap = create(BoardSnapshotSchema, {
      control: create(DispatchControlStateSchema, { suspended: false }),
      escalations: [],
    });
    const observerRole: ConsoleRole = "readonly_observer";
    await act(async () => {
      root.render(
        withQuery(<ObservabilityView snapshot={snap} role={observerRole} streamStatus="live" />),
      );
      await Promise.resolve();
    });
    await flush();
    expect(container.textContent).toContain("Operational reliability");
    expect(container.textContent).toContain("No modelled health impact");
    expect(container.textContent).toContain(
      "restricted to Coordinator, DPO, PI, and Medical Director",
    );
    expect(container.textContent).not.toContain("Phone reveal attempts");
    vi.unstubAllGlobals();
  });
});
