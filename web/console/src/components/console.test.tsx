// @vitest-environment jsdom
import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError } from "@connectrpc/connect";
import { onlineManager, QueryClient, QueryClientProvider } from "@tanstack/react-query";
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
  ListRespondersResponseSchema,
  ListTasksResponseSchema,
  LocationCallbackTaskSchema,
  RevealReason,
  TaskCountsSchema,
} from "../gen/sauti/v1/console_pb";
import { UNATTENDED } from "../lib/activity";
import type { ConsoleRole } from "../lib/auth";
import { SETTLE_MS, useSettled } from "../lib/useSettled";
import { type OutcomeControls, OutcomeNotice, useOutcome } from "../ui/Notice";
import { AuditView } from "./AuditView";
import { BoardView } from "./BoardView";
import { FacilityMap } from "./FacilityMap";
import { IncidentDrawer } from "./IncidentDrawer";
import { ObservabilityView } from "./ObservabilityView";
import { RespondersView } from "./RespondersView";
import { RevealDialog } from "./RevealDialog";
import { TasksView } from "./TasksView";

const mocks = vi.hoisted(() => ({
  revealCallerPhone: vi.fn(),
  getIncident: vi.fn(),
  getGazetteer: vi.fn(),
  getEMSLink: vi.fn(),
  listTasks: vi.fn(),
  listResponders: vi.fn(),
  getResponderHistory: vi.fn(),
  setResponderAvailability: vi.fn(),
  updateBreachStage: vi.fn(),
  listControlLog: vi.fn(),
  listRevealLog: vi.fn(),
  suspendDispatch: vi.fn(),
  resumeDispatch: vi.fn(),
  closeIncident: vi.fn(),
  acknowledgeEscalation: vi.fn(),
  advanceDSR: vi.fn(),
  setFollowUpConsent: vi.fn(),
  splitIncident: vi.fn(),
}));

vi.mock("../lib/client", () => ({
  consoleClient: {
    revealCallerPhone: mocks.revealCallerPhone,
    getIncident: mocks.getIncident,
    getGazetteer: mocks.getGazetteer,
    getEMSLink: mocks.getEMSLink,
    listTasks: mocks.listTasks,
    listResponders: mocks.listResponders,
    getResponderHistory: mocks.getResponderHistory,
    setResponderAvailability: mocks.setResponderAvailability,
    updateBreachStage: mocks.updateBreachStage,
    listControlLog: mocks.listControlLog,
    listRevealLog: mocks.listRevealLog,
    suspendDispatch: mocks.suspendDispatch,
    resumeDispatch: mocks.resumeDispatch,
    closeIncident: mocks.closeIncident,
    acknowledgeEscalation: mocks.acknowledgeEscalation,
    advanceDSR: mocks.advanceDSR,
    setFollowUpConsent: mocks.setFollowUpConsent,
    splitIncident: mocks.splitIncident,
  },
}));

function SettledProbe(props: { value: string; report: (settled: boolean) => void }) {
  props.report(useSettled(props.value, SETTLE_MS));
  return null;
}

function OutcomeProbe({ report }: { report: (outcome: OutcomeControls) => void }) {
  const outcome = useOutcome();
  report(outcome);
  return <OutcomeNotice controls={outcome} />;
}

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

function button(root: ParentNode, text: string): HTMLButtonElement | undefined {
  return Array.from(root.querySelectorAll("button")).find((b) => b.textContent?.includes(text));
}

async function press(el: HTMLElement | null | undefined) {
  await act(async () => {
    el?.click();
    await Promise.resolve();
  });
}

async function type(input: HTMLInputElement | null | undefined, value: string) {
  await act(async () => {
    const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")?.set;
    setter?.call(input, value);
    input?.dispatchEvent(new Event("input", { bubbles: true }));
  });
}

function labelled(root: ParentNode, label: string): HTMLInputElement | null {
  const el = Array.from(root.querySelectorAll("label")).find((l) => l.textContent?.includes(label));
  return el ? root.querySelector<HTMLInputElement>(`[id="${el.htmlFor}"]`) : null;
}

async function choose(select: HTMLSelectElement | null | undefined, value: string) {
  await act(async () => {
    if (select) select.value = value;
    select?.dispatchEvent(new Event("change", { bubbles: true }));
  });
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
        <RevealDialog
          incidentId="inc-1"
          reference="SD-1001"
          callbackGiven={false}
          onClose={() => {}}
        />,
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
    expect(nestedRevealDialog?.isConnected).toBe(false);
    expect(container.querySelectorAll("dialog[open]").length).toBe(1);

    const closeBtn = Array.from(container.querySelectorAll("button")).find((b) =>
      b.textContent?.includes("Close incident"),
    );
    expect(closeBtn).toBeTruthy();
  });

  it("a revealed number is gone after the computer slept past its limit", async () => {
    vi.useFakeTimers();
    mocks.revealCallerPhone.mockResolvedValueOnce({ phoneE164: "+256771000123", ttlSeconds: 60 });
    await act(async () => {
      root.render(
        <RevealDialog
          incidentId="inc-1"
          reference="SD-1001"
          callbackGiven={false}
          onClose={() => {}}
        />,
      );
    });
    await press(container.querySelector<HTMLInputElement>('input[type="radio"]'));
    await press(button(container, "Log & reveal"));
    expect(document.activeElement?.textContent).toBe("Caller number +256771000123");

    // Sleep moves the clock on without running any timer.
    vi.setSystemTime(Date.now() + 3_600_000);
    await act(async () => vi.advanceTimersByTime(500));
    expect(container.textContent).not.toContain("+256771000123");
    expect(container.textContent).toContain("has been cleared");
  });

  it("IncidentDrawer follows the live board, and never says that nobody is assigned", async () => {
    const summary = (version: bigint) =>
      create(IncidentSummarySchema, { id: "inc-9", reference: "SD-9", state: "assigned", version });
    const accepted = { role: "vht", responderId: "responder-1" };
    mocks.getIncident
      .mockResolvedValueOnce({ detail: create(IncidentDetailSchema, { incident: summary(1n) }) })
      .mockResolvedValue({
        detail: create(IncidentDetailSchema, { incident: summary(2n), assignments: [accepted] }),
      });
    const client = new QueryClient();
    const role: ConsoleRole = "coordinator";
    const drawer = (version: bigint) => (
      <QueryClientProvider client={client}>
        <IncidentDrawer
          incidentId="inc-9"
          role={role}
          incidents={[summary(version)]}
          onClose={() => {}}
          onMutated={() => {}}
        />
      </QueryClientProvider>
    );
    await act(async () => root.render(drawer(1n)));
    await flush();
    await press(button(container, "Close incident"));
    const question = () => container.querySelector('dialog[role="alertdialog"]')?.textContent;
    expect(question()).toContain("Any responder who has accepted is released.");

    await act(async () => root.render(drawer(2n)));
    await flush();
    expect(mocks.getIncident).toHaveBeenCalledTimes(2);
    expect(question()).toContain("Assigned responders are released (1 shown here).");
  });

  describe("IncidentDrawer on a moving board", () => {
    const summary = (version: bigint, state = "dispatching") =>
      create(IncidentSummarySchema, { id: "i", reference: "SD-9", state, version });
    const detail = (version: bigint, state?: string, escalations: bigint[] = []) => ({
      detail: create(IncidentDetailSchema, {
        incident: summary(version, state),
        events: escalations.map((seq) => ({ seq, type: "incident.escalated", payloadJson: "{}" })),
      }),
    });
    let client: QueryClient;
    const role: ConsoleRole = "coordinator";
    /** The incidents that the board lists as not acknowledged. Undefined: no board to ask. */
    let waiting: { incidentId: string }[] | undefined;
    const show = async (...board: ReturnType<typeof summary>[]) => {
      await act(async () =>
        root.render(
          <QueryClientProvider client={client}>
            <IncidentDrawer
              incidentId="i"
              role={role}
              incidents={board}
              escalations={waiting}
              onClose={() => {}}
              onMutated={() => {}}
            />
          </QueryClientProvider>,
        ),
      );
      await act(async () => vi.advanceTimersByTimeAsync(1));
    };
    const heading = () => container.querySelector("dialog p")?.textContent;

    beforeEach(() => {
      waiting = undefined;
      vi.useFakeTimers();
      client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    });

    it("catches up when the board moves again during a reload", async () => {
      mocks.getIncident.mockResolvedValueOnce(detail(1n));
      await show(summary(1n));
      let answer: (value: unknown) => void = () => {};
      mocks.getIncident
        .mockImplementationOnce(() => new Promise((resolve) => (answer = resolve)))
        .mockResolvedValue(detail(3n));
      await show(summary(2n));
      await show(summary(3n));
      await act(async () => answer(detail(2n)));
      expect(heading()).toContain("v3");
    });

    it("tries again by itself after a failed reload", async () => {
      mocks.getIncident
        .mockResolvedValueOnce(detail(1n))
        .mockRejectedValueOnce(new Error("offline"))
        .mockResolvedValue(detail(2n));
      await show(summary(1n));
      await show(summary(2n));
      expect(heading()).toContain("v1");
      await act(async () => vi.advanceTimersByTimeAsync(10_000));
      expect(heading()).toContain("v2");
    });

    it("shows that someone else closed the incident, which takes it off the board", async () => {
      mocks.getIncident.mockResolvedValueOnce(detail(1n)).mockResolvedValue(detail(2n, "closed"));
      await show(summary(1n));
      expect(button(container, "Close incident")).toBeDefined();
      await show();
      expect(heading()).toContain("Closed");
      expect(button(container, "Close incident")).toBeUndefined();
    });

    it("does not acknowledge an escalation that arrived under the pointer", async () => {
      mocks.acknowledgeEscalation.mockResolvedValue({});
      mocks.getIncident
        .mockResolvedValueOnce(detail(4n, undefined, [4n]))
        .mockResolvedValue(detail(7n, undefined, [4n, 7n]));
      await show(summary(4n));
      await act(async () => vi.advanceTimersByTimeAsync(700));
      expect(button(container, "Acknowledge through #4")?.ariaDisabled).toBeFalsy();
      await show(summary(7n));
      await press(button(container, "Acknowledge through #7"));
      expect(mocks.acknowledgeEscalation).not.toHaveBeenCalled();
      await act(async () => vi.advanceTimersByTimeAsync(700));
      await press(button(container, "Acknowledge through #7"));
      expect(mocks.acknowledgeEscalation).toHaveBeenCalledWith({ incidentId: "i", seq: 7n });
    });

    describe("acknowledging", () => {
      const offered = () => button(container, "Acknowledge through")?.textContent;
      const settle = () => act(async () => vi.advanceTimersByTimeAsync(700));

      it("is not offered again once it is done, until another escalation arrives", async () => {
        mocks.acknowledgeEscalation.mockResolvedValue({});
        mocks.getIncident.mockResolvedValue(detail(5n, undefined, [4n]));
        waiting = [{ incidentId: "i" }];
        await show(summary(5n));
        await settle();
        const pressed = button(container, "Acknowledge through #4");
        pressed?.focus();
        await press(pressed);
        await act(async () => vi.advanceTimersByTimeAsync(1));
        // The board still lists it, because its next reading has not arrived.
        expect(offered()).toBeUndefined();
        expect(container.querySelector("[role=status]")?.textContent).toContain(
          "Escalation acknowledged.",
        );
        // The pressed button is gone, and focus stays with the work.
        expect(document.activeElement?.getAttribute("aria-label")).toBe("Incident actions");

        mocks.getIncident.mockResolvedValue(detail(7n, undefined, [4n, 7n]));
        await show(summary(7n));
        expect(offered()).toBe("Acknowledge through #7");
      });

      it("is not offered when somebody else has done it", async () => {
        mocks.getIncident.mockResolvedValue(detail(5n, undefined, [4n]));
        waiting = [{ incidentId: "i" }];
        await show(summary(5n));
        button(container, "Acknowledge through #4")?.focus();
        waiting = [{ incidentId: "another" }];
        await show(summary(5n));
        expect(offered()).toBeUndefined();
        expect(document.activeElement?.getAttribute("aria-label")).toBe("Incident actions");
      });

      it("is offered while the board does not know of the escalation yet", async () => {
        mocks.getIncident.mockResolvedValue(detail(5n, undefined, [5n]));
        waiting = [];
        await show(summary(4n));
        expect(offered()).toBe("Acknowledge through #5");
        // A long queue is cut short, so an open incident can be missing from it.
        await show();
        expect(offered()).toBe("Acknowledge through #5");
      });

      it("is offered again when it was not confirmed", async () => {
        mocks.acknowledgeEscalation.mockRejectedValue(new ConnectError("down", Code.Unavailable));
        mocks.getIncident.mockResolvedValue(detail(5n, undefined, [4n]));
        await show(summary(5n));
        await settle();
        await press(button(container, "Acknowledge through #4"));
        await act(async () => vi.advanceTimersByTimeAsync(1));
        expect(container.textContent).toContain("Acknowledge escalation was not confirmed.");
        expect(offered()).toBe("Acknowledge through #4");
      });
    });

    it("tells the server which reloads nobody asked for", async () => {
      mocks.getIncident.mockResolvedValueOnce(detail(1n)).mockResolvedValue(detail(2n));
      await show(summary(1n));
      await show(summary(2n));
      expect(mocks.getIncident.mock.calls.map(([, options]) => options)).toEqual([{}, UNATTENDED]);
    });
  });

  it("the task lists follow the live counts, so they cannot give a false all-clear", async () => {
    const callback = create(LocationCallbackTaskSchema, { incidentId: "i", reference: "SD-3" });
    mocks.listTasks
      .mockResolvedValueOnce(create(ListTasksResponseSchema, {}))
      .mockResolvedValue(create(ListTasksResponseSchema, { locationCallbacks: [callback] }));
    const client = new QueryClient();
    const role: ConsoleRole = "coordinator";
    const tasks = (locationCallbacks: number) => (
      <QueryClientProvider client={client}>
        <TasksView
          role={role}
          counts={create(TaskCountsSchema, { locationCallbacks })}
          onMutated={() => {}}
        />
      </QueryClientProvider>
    );
    await act(async () => root.render(tasks(0)));
    await flush();
    expect(container.textContent).toContain("No active incidents are waiting");
    await act(async () => root.render(tasks(1)));
    await flush();
    expect(container.textContent).not.toContain("No active incidents are waiting");
    expect(container.textContent).toContain("SD-3");
    expect(mocks.listTasks).toHaveBeenLastCalledWith({}, UNATTENDED);
  });

  describe("the responder registry", () => {
    const [a, b] = ["responder-aaaa1111", "responder-bbbb2222"] as const;
    const list = (onShift: string[]) =>
      create(ListRespondersResponseSchema, {
        responders: [a, b].map((id) => ({ id, role: "vht", onShiftNow: onShift.includes(id) })),
      });
    const pass = (ms: number) => act(async () => vi.advanceTimersByTimeAsync(ms));
    const row = (id: string) =>
      Array.from(container.querySelectorAll("tr")).find((tr) =>
        tr.textContent?.includes(id.slice(-8)),
      ) ?? container;

    beforeEach(async () => {
      vi.useFakeTimers();
      mocks.listResponders.mockResolvedValue(list([a, b]));
      mocks.getResponderHistory.mockResolvedValue({ items: [] });
      const role: ConsoleRole = "coordinator";
      await act(async () => root.render(withQuery(<RespondersView role={role} />)));
      await pass(1_000);
    });

    it("follows shifts that change elsewhere, and says that nobody asked for the reload", async () => {
      await press(row(a).querySelector("button"));
      await pass(10);
      expect(row(b).textContent).toContain("Set off-shift");
      mocks.listResponders.mockResolvedValue(list([a]));
      await pass(30_000);
      expect(row(b).textContent).toContain("Set on-shift");
      expect(mocks.listResponders).toHaveBeenLastCalledWith({}, UNATTENDED);
      expect(mocks.getResponderHistory).toHaveBeenLastCalledWith(
        { responderId: a, limit: 25 },
        UNATTENDED,
      );
    });

    it("does not turn a press for off shift into one for on shift", async () => {
      mocks.setResponderAvailability.mockResolvedValue({});
      mocks.listResponders.mockResolvedValue(list([a]));
      await pass(29_100);
      expect(button(row(b), "Set on-shift")).toBeTruthy();
      await press(button(row(b), "Set on-shift"));
      await pass(10);
      expect(mocks.setResponderAvailability).not.toHaveBeenCalled();
      await pass(700);
      await press(button(row(b), "Set on-shift"));
      expect(mocks.setResponderAvailability).toHaveBeenCalledWith({
        responderId: b,
        available: true,
      });
    });

    it("a button that has changed a shift waits for the list that shows it", async () => {
      mocks.setResponderAvailability.mockResolvedValue({});
      let answer: (v: unknown) => void = () => {};
      mocks.listResponders.mockImplementation(() => new Promise((resolve) => (answer = resolve)));
      await press(button(row(b), "Set off-shift"));
      await pass(5_000);
      expect(container.textContent).toContain("set off shift.");
      expect(button(row(b), "Set off-shift")?.ariaDisabled).toBe("true");
      await press(button(row(b), "Set off-shift"));
      expect(mocks.setResponderAvailability).toHaveBeenCalledTimes(1);
      await act(async () => answer(list([a])));
      await pass(1_000);
      expect(button(row(b), "Set on-shift")?.ariaDisabled).not.toBe("true");
    });

    it("a shift change on its way still holds its button after a filter hid the row", async () => {
      mocks.setResponderAvailability.mockReturnValue(new Promise(() => {}));
      await press(button(row(b), "Set off-shift"));
      await press(button(container, "Transporter"));
      expect(container.textContent).not.toContain(b.slice(-8));
      await press(button(container, "All"));
      await pass(1_000);
      expect(button(row(b), "Set off-shift")?.ariaDisabled).toBe("true");
      await press(button(row(b), "Set off-shift"));
      expect(mocks.setResponderAvailability).toHaveBeenCalledTimes(1);
      expect(button(row(a), "Set off-shift")?.ariaDisabled).not.toBe("true");
    });

    it("a shift change that gets no answer holds up no other", async () => {
      mocks.setResponderAvailability.mockReturnValue(new Promise(() => {}));
      await press(button(row(a), "Set off-shift"));
      await press(button(row(b), "Set off-shift"));
      await pass(10);
      expect(mocks.setResponderAvailability).toHaveBeenCalledTimes(2);
      expect([a, b].map((id) => button(row(id), "Set off-shift")?.ariaDisabled)).toEqual([
        "true",
        "true",
      ]);
    });
  });

  it("a half-filled task form survives reloads that keep failing", async () => {
    vi.useFakeTimers();
    mocks.listTasks.mockRejectedValue(new ConnectError("store unavailable", Code.Unavailable));
    const role: ConsoleRole = "coordinator";
    await act(async () => root.render(withQuery(<TasksView role={role} onMutated={() => {}} />)));
    await act(async () => vi.advanceTimersByTimeAsync(10));
    await type(labelled(container, "Coded summary"), "BR-2026-009");
    let answer: (reason: Error) => void = () => {};
    mocks.listTasks.mockImplementation(() => new Promise((_, reject) => (answer = reject)));
    await act(async () => vi.advanceTimersByTimeAsync(31_000));
    expect(mocks.listTasks).toHaveBeenCalledTimes(2);
    expect(labelled(container, "Coded summary")?.value).toBe("BR-2026-009");
    expect(container.textContent).toContain("Unable to load location callback queue.");
    await act(async () => answer(new Error("still down")));
    expect(labelled(container, "Coded summary")?.value).toBe("BR-2026-009");
  });

  it("an escalation list that changes and changes back starts the wait again", async () => {
    vi.useFakeTimers();
    let settled = true;
    const report = (now: boolean) => {
      settled = now;
    };
    const show = (value: string) =>
      act(async () => root.render(<SettledProbe value={value} report={report} />));
    await show("A");
    await act(async () => vi.advanceTimersByTimeAsync(SETTLE_MS));
    expect(settled).toBe(true);
    await show("A,B");
    await act(async () => vi.advanceTimersByTimeAsync(100));
    await show("A");
    expect(settled).toBe(false);
    await act(async () => vi.advanceTimersByTimeAsync(SETTLE_MS));
    expect(settled).toBe(true);
  });

  it("announces a second result that has the same words as the first", async () => {
    let outcome: OutcomeControls | undefined;
    const report = (now: OutcomeControls) => {
      outcome = now;
    };
    await act(async () => root.render(<OutcomeProbe report={report} />));
    const shown = () => container.querySelector("[role=status] p");
    await act(async () => outcome?.succeed("Saved."));
    const first = shown();
    await act(async () => outcome?.succeed("Saved."));
    expect(shown()?.textContent).toBe("Saved.");
    expect(shown()).not.toBe(first);
  });

  describe("splitting a merged call out", () => {
    const [a, b, c] = ["call-aaaa1111", "call-bbbb2222", "call-cccc3333"] as const;
    type Step = ["merge_absorbed" | "split", string];
    let history: Step[];
    let client: QueryClient;

    beforeEach(() => {
      history = [];
      client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
      mocks.getIncident.mockImplementation(async ({ incidentId }: { incidentId: string }) => ({
        detail: create(IncidentDetailSchema, {
          incident: survivor(),
          events: history.flatMap(([type, from], i) => {
            if (incidentId === "i") {
              const payloadJson = JSON.stringify({ from });
              return [{ seq: BigInt(i + 1), type: `incident.${type}`, payloadJson }];
            }
            // On the merged call itself, the merge has another number.
            if (from !== incidentId || type === "split") return [];
            return [{ seq: BigInt(i + 101), type: "incident.merged" }];
          }),
        }),
      }));
      mocks.splitIncident.mockResolvedValue({});
    });

    const survivor = () =>
      create(IncidentSummarySchema, {
        id: "i",
        reference: "SD-7",
        state: "dispatching",
        version: BigInt(history.length),
      });
    /** The board and the drawer reach the state after these further steps. */
    const reach = async (...steps: Step[]) => {
      history.push(...steps);
      const role: ConsoleRole = "coordinator";
      await act(async () =>
        root.render(
          <QueryClientProvider client={client}>
            <IncidentDrawer
              incidentId="i"
              role={role}
              incidents={[survivor()]}
              onClose={() => {}}
              onMutated={() => {}}
            />
          </QueryClientProvider>,
        ),
      );
      await flush();
      await flush();
    };
    const choice = () => container.querySelector("select");
    const question = () => container.querySelector('dialog[role="alertdialog"]');
    const answer = async () => {
      await press(button(question() ?? container, "Split Incident …aaaa1111"));
      await flush();
    };

    it("names the call, and sends the merge that it undoes", async () => {
      await reach(["merge_absorbed", a], ["merge_absorbed", b]);
      await press(button(container, "Split"));
      expect(question()?.textContent).toContain("Split Incident …aaaa1111 from SD-7?");
      await answer();
      expect(mocks.splitIncident.mock.calls).toEqual([
        [{ survivorId: "i", memberId: a, expectedMergeSeq: 101n }],
      ]);
    });

    it("keeps the chosen call when another one is merged, until it is split out", async () => {
      await reach(["merge_absorbed", a], ["merge_absorbed", b]);
      await choose(choice(), b);
      await reach(["merge_absorbed", c]);
      expect(choice()?.value).toBe(b);
      await reach(["split", b]);
      expect(choice()?.value).toBe(a);
      await reach(["merge_absorbed", b]);
      expect(choice()?.value).toBe(a);
    });

    it("an open question keeps its call when someone else splits that call", async () => {
      await reach(["merge_absorbed", a], ["merge_absorbed", b]);
      await press(button(container, "Split"));
      await reach(["split", a]);
      // The form behind it has moved on to the call that is left.
      expect(choice()?.value).toBe(b);
      expect(question()?.textContent).toContain("Split Incident …aaaa1111 from SD-7?");
      await answer();
      expect(mocks.splitIncident.mock.calls.map(([sent]) => sent.memberId)).toEqual([a]);
    });

    it("an open question keeps its merge when the same call is merged again", async () => {
      await reach(["merge_absorbed", a]);
      await press(button(container, "Split"));
      await reach(["split", a], ["merge_absorbed", a]);
      await answer();
      // The server refuses this number, because the call is in a later merge now.
      expect(mocks.splitIncident.mock.calls.map(([sent]) => sent.expectedMergeSeq)).toEqual([101n]);
      await press(button(container, "Split"));
      await answer();
      expect(mocks.splitIncident.mock.lastCall?.[0].expectedMergeSeq).toBe(103n);
    });

    it("cannot be asked for while the merge is not known", async () => {
      const load = mocks.getIncident.getMockImplementation();
      mocks.getIncident.mockImplementation(async (request: { incidentId: string }) => {
        if (request.incidentId !== "i") throw new ConnectError("down", Code.Unavailable);
        return load?.(request);
      });
      await reach(["merge_absorbed", a]);
      await press(button(container, "Split"));
      expect(question()).toBeNull();
      expect(container.textContent).toContain("Unable to check how this call was merged");
      mocks.getIncident.mockImplementation(load ?? (async () => ({})));
      await press(button(container, "Retry"));
      await flush();
      await press(button(container, "Split"));
      expect(question()).not.toBeNull();
    });
  });

  it("the task lists say that the device is offline instead of loading for ever", async () => {
    const online = vi.spyOn(onlineManager, "isOnline").mockReturnValue(false);
    const role: ConsoleRole = "coordinator";
    await act(async () => root.render(withQuery(<TasksView role={role} onMutated={() => {}} />)));
    await flush();
    expect(container.textContent).toContain("This device is offline.");
    expect(mocks.listTasks).not.toHaveBeenCalled();
    online.mockRestore();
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
    // Dispatch never waits for the place, so nobody may read here that it does.
    expect(container.textContent).toContain("Dispatch does not wait for the exact place");
    expect(container.textContent).not.toContain("before dispatch");
    expect(container.textContent).toContain("SD-9001");
    expect(container.textContent).toContain("Form 7: PDPO-F7-2026-01");

    const closeDirectBtn = Array.from(container.querySelectorAll("button")).find((b) =>
      b.textContent?.includes("Close (PDPO no subject notice)"),
    );
    expect(closeDirectBtn).toBeTruthy();

    await press(closeDirectBtn);
    expect(mocks.updateBreachStage).not.toHaveBeenCalled();
    const question = container.querySelector('dialog[role="alertdialog"]');
    expect(question?.textContent).toContain("PDPO directed no subject notice");
    expect(document.activeElement?.textContent).toBe("Go back");
    await press(button(question ?? container, "Close breach"));

    expect(mocks.updateBreachStage).toHaveBeenCalledWith({
      id: "br-1",
      status: "closed",
      pdpoForm7Ref: "PDPO-F7-2026-01",
      subjectNoticeDirective: "directed_no_notify",
    });
  });

  it("a breach confirmation states what will be stored, and deadlines run until PDPO is told", async () => {
    const past = timestampFromDate(new Date(Date.now() - 2 * 86_400_000));
    mocks.listTasks.mockResolvedValue(
      create(ListTasksResponseSchema, {
        breaches: [
          create(BreachRecordSchema, {
            id: "br-2",
            summaryCode: "BR-2026-002",
            severity: "high",
            status: "contained",
            dueImmediate: past,
            due24h: past,
            pdpoForm7Ref: "PDPO-F7-2",
            subjectNoticeDirective: "directed_notify",
          }),
        ],
      }),
    );
    mocks.updateBreachStage.mockResolvedValue({});
    const role: ConsoleRole = "dpo";
    await act(async () => root.render(withQuery(<TasksView role={role} onMutated={() => {}} />)));
    await flush();
    const item = Array.from(container.querySelectorAll("li")).find((li) =>
      li.textContent?.startsWith("BR-2026-002"),
    );
    expect(item?.textContent).toMatch(/Immediate \(Form 7\): [^:]*overdue24h: [^:]*overdue/);
    const directive = item?.querySelector("select");
    expect(Array.from(directive?.options ?? [], (o) => o.value)).not.toContain("");

    await type(labelled(container, "PDPO Form 7 ref for BR-2026-002"), "");
    await press(button(container, "Advance to notified authority"));
    const question = container.querySelector('dialog[role="alertdialog"]');
    expect(question?.textContent).toContain("Form 7 reference: PDPO-F7-2.");
    await press(button(question ?? container, "Move to notified authority"));
    expect(mocks.updateBreachStage).toHaveBeenCalledWith({
      id: "br-2",
      status: "notified_authority",
      pdpoForm7Ref: "PDPO-F7-2",
      subjectNoticeDirective: "",
    });
  });

  it("a consent result names what was sent, keeps later typing, and withdrawal asks first", async () => {
    const known = ["100-204-7710", "101-204-7711"].map((reference, i) =>
      create(IncidentSummarySchema, { id: `inc-${i}`, reference }),
    );
    mocks.listTasks.mockResolvedValue(create(ListTasksResponseSchema, {}));
    let finish = () => {};
    mocks.setFollowUpConsent.mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          finish = () => resolve({});
        }),
    );
    const role: ConsoleRole = "coordinator";
    await act(async () =>
      root.render(withQuery(<TasksView role={role} incidents={known} onMutated={() => {}} />)),
    );
    await flush();
    const reference = () => labelled(container, "Incident reference or ID");
    const consent = Array.from(container.querySelectorAll("select")).find((s) =>
      Array.from(s.options).some((o) => o.value === "withdrawn"),
    );
    await type(reference(), "100-204-7710");
    await choose(consent, "declined");
    await press(button(container, "Record consent"));
    await type(reference(), "101-204-7711");
    await choose(consent, "withdrawn");
    await act(async () => finish());
    await flush();
    expect(container.textContent).toContain("Consent for 100-204-7710 recorded as declined.");
    expect(reference()?.value).toBe("101-204-7711");

    await press(button(container, "Record consent"));
    expect(mocks.setFollowUpConsent).toHaveBeenCalledTimes(1);
    const question = container.querySelector('dialog[role="alertdialog"]');
    expect(question?.textContent).toContain("Withdrawal is final.");
    await press(button(question ?? container, "Record withdrawal"));
    expect(mocks.setFollowUpConsent).toHaveBeenLastCalledWith({
      incidentId: "inc-1",
      consentStatus: "withdrawn",
      waiverReason: "",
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

    const input = labelled(container, "Dispatch control reason");
    expect(input).toBeTruthy();
    await press(button(container, "Suspend dispatch"));
    expect(container.textContent).toContain("Enter a reason for the register");
    expect(document.activeElement).toBe(input);

    await type(input, "drill");
    await press(button(container, "Suspend dispatch"));
    expect(mocks.suspendDispatch).not.toHaveBeenCalled();
    await press(button(container, "Suspend dispatch now"));
    expect(mocks.suspendDispatch).toHaveBeenCalledWith({ reason: "drill" });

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
            onRefresh={async () => true}
          />,
        ),
      );
      await Promise.resolve();
    });
    expect(container.textContent).toContain("No incidents yet.");
    expect(container.textContent).not.toContain("No incidents match the current filter.");

    await type(labelled(container, "Search incidents"), "no-such-ref");
    expect(container.textContent).toContain("No incidents match the current filter.");
  });

  it("a double press acknowledges one escalation, not the next one that slides into its place", async () => {
    vi.useFakeTimers();
    mocks.getGazetteer.mockResolvedValue(create(GetGazetteerResponseSchema, {}));
    mocks.acknowledgeEscalation.mockResolvedValue({});
    const role: ConsoleRole = "coordinator";
    const board = (references: string[]) =>
      withQuery(
        <BoardView
          snapshot={create(BoardSnapshotSchema, {
            escalations: references.map((reference) => ({
              incidentId: reference,
              reference,
              seq: 1n,
              reasons: ["red_no_acceptance"],
            })),
          })}
          role={role}
          includeTerminal={false}
          onToggleTerminal={() => {}}
          onRefresh={async () => true}
        />,
      );
    const settle = () => act(async () => vi.advanceTimersByTimeAsync(700));
    const acknowledged = () =>
      mocks.acknowledgeEscalation.mock.calls.map(([request]) => request.incidentId);

    await act(async () => root.render(board(["first", "second"])));
    await settle();
    await press(button(container, "Acknowledge first"));
    await act(async () => vi.advanceTimersByTimeAsync(10));
    await act(async () => root.render(board(["second"])));
    await press(button(container, "Acknowledge second"));
    expect(acknowledged()).toEqual(["first"]);

    await settle();
    await press(button(container, "Acknowledge second"));
    expect(acknowledged()).toEqual(["first", "second"]);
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
        environment: "dev",
        laboratory: true,
        production_ready: false,
        protocol_status: "pending",
        gated_flags_on: [],
        speech_assist: false,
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
    expect(container.textContent).toContain("Start gates");
    expect(container.textContent).toContain("pending");
    expect(container.textContent).toContain("Production ready");
    expect(container.textContent).toContain(
      "restricted to Coordinator, DPO, PI, and Medical Director",
    );
    expect(container.textContent).not.toContain("Phone reveal attempts");
    vi.unstubAllGlobals();
  });
});
