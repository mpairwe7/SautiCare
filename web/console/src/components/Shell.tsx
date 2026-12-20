import {
  Activity,
  BarChart3,
  ClipboardCheck,
  LogOut,
  RefreshCw,
  ShieldCheck,
  Users,
  Volume2,
  VolumeX,
} from "lucide-react";
import { type ReactNode, useEffect, useRef, useState } from "react";
import type { BoardSnapshot } from "../gen/sauti/v1/console_pb";
import { type AuthSession, ROLE_LABELS } from "../lib/auth";
import { formatEAT } from "../lib/format";
import type { StreamStatus } from "../lib/stream";

export type ConsoleTab = "board" | "tasks" | "responders" | "audit" | "reports";

interface ShellProps {
  session: AuthSession;
  snapshot: BoardSnapshot | null;
  streamStatus: StreamStatus;
  lastReceivedMs: number | null;
  onRefresh: () => void;
  activeTab: ConsoleTab;
  onSelectTab: (tab: ConsoleTab) => void;
  onLogout: () => void;
  children: ReactNode;
}

const STREAM_BADGE: Record<StreamStatus, { label: string; dot: string }> = {
  live: { label: "Live stream", dot: "bg-t-green" },
  connecting: { label: "Connecting", dot: "bg-t-pending" },
  reconnecting: { label: "Reconnecting", dot: "bg-t-yellow" },
  error: { label: "Fallback poll", dot: "bg-t-red" },
};

function playAlertChime(): void {
  const AudioCtx = window.AudioContext;
  if (typeof AudioCtx !== "function") return;
  const ctx = new AudioCtx();
  if (ctx.state === "suspended") {
    void ctx.close();
    return;
  }
  const osc = ctx.createOscillator();
  const gain = ctx.createGain();
  osc.type = "sine";
  osc.frequency.setValueAtTime(880, ctx.currentTime);
  osc.frequency.setValueAtTime(660, ctx.currentTime + 0.14);
  gain.gain.setValueAtTime(0.08, ctx.currentTime);
  gain.gain.exponentialRampToValueAtTime(0.001, ctx.currentTime + 0.32);
  osc.connect(gain);
  gain.connect(ctx.destination);
  let closed = false;
  const cleanup = () => {
    if (closed) return;
    closed = true;
    void ctx.close();
  };
  const fallback = window.setTimeout(cleanup, 600);
  osc.onended = () => {
    window.clearTimeout(fallback);
    cleanup();
  };
  osc.start();
  osc.stop(ctx.currentTime + 0.32);
}

export function Shell({
  session,
  snapshot,
  streamStatus,
  lastReceivedMs,
  onRefresh,
  activeTab,
  onSelectTab,
  onLogout,
  children,
}: ShellProps) {
  const [soundEnabled, setSoundEnabled] = useState(false);
  const [announcement, setAnnouncement] = useState("");
  const [nowMs, setNowMs] = useState(() => Date.now());
  const seenEscKeysRef = useRef<Set<string> | null>(null);

  useEffect(() => {
    const id = setInterval(() => setNowMs(Date.now()), 5_000);
    return () => clearInterval(id);
  }, []);

  useEffect(() => {
    const escalations = snapshot?.escalations ?? [];
    const currentKeys = new Set(escalations.map((e) => `${e.incidentId}:${e.seq.toString()}`));
    if (seenEscKeysRef.current === null) {
      seenEscKeysRef.current = currentKeys;
      return;
    }
    const newlyArrived = escalations.filter(
      (e) => !seenEscKeysRef.current?.has(`${e.incidentId}:${e.seq.toString()}`),
    );
    seenEscKeysRef.current = currentKeys;
    if (newlyArrived.length > 0) {
      const first = newlyArrived[0];
      if (first) {
        const prefix =
          newlyArrived.length > 1
            ? `${newlyArrived.length} new escalations (latest: `
            : "New escalation on ";
        const suffix = newlyArrived.length > 1 ? ")." : ".";
        setAnnouncement(
          `${prefix}incident ${first.reference}: ${first.reasons.join(", ")}${suffix}`,
        );
      }
      if (soundEnabled) playAlertChime();
    }
  }, [snapshot?.escalations, soundEnabled]);

  const counts = snapshot?.taskCounts;
  const openTasks =
    (counts?.unackedEscalations ?? 0) +
    (counts?.locationCallbacks ?? 0) +
    (counts?.followUpsPending ?? 0) +
    (counts?.dsrsOpen ?? 0) +
    (counts?.breachesOpen ?? 0);

  const tabs: Array<{
    id: ConsoleTab;
    label: string;
    icon: typeof Activity;
    badge?: number | undefined;
    urgent?: boolean | undefined;
  }> = [
    {
      id: "board",
      label: "Live Board",
      icon: Activity,
      badge: snapshot?.totalActiveCount || snapshot?.incidents.length || 0,
    },
    {
      id: "tasks",
      label: "Tasks & Tool 4",
      icon: ClipboardCheck,
      badge: openTasks,
      urgent:
        (counts?.unackedEscalations ?? 0) > 0 ||
        (counts?.locationCallbacks ?? 0) > 0 ||
        (counts?.dsrsOverdue ?? 0) > 0 ||
        (counts?.breachesOpen ?? 0) > 0,
    },
    { id: "responders", label: "Responders", icon: Users },
    { id: "audit", label: "Audit & Control", icon: ShieldCheck },
    { id: "reports", label: "MoH & Financing", icon: BarChart3 },
  ];

  const badge = STREAM_BADGE[streamStatus];
  const suspended = Boolean(snapshot?.control?.suspended);
  const surge = Boolean(snapshot?.surge?.surge);
  const staleSec = lastReceivedMs ? Math.max(0, Math.floor((nowMs - lastReceivedMs) / 1000)) : 0;
  const isStale = streamStatus !== "live" && lastReceivedMs !== null && staleSec >= 30;

  return (
    <div className="min-h-screen bg-canvas text-ink">
      <a href="#main" className="skip-link">
        Skip to workspace
      </a>

      <div aria-live="assertive" aria-atomic="true" className="sr-only">
        {announcement}
      </div>

      {isStale || streamStatus === "error" ? (
        <div
          role="alert"
          className="flex flex-wrap items-center justify-between gap-2 border-b border-t-red/30 bg-red-tint px-5 py-2 text-sm font-semibold text-t-red"
        >
          <span>
            Live stream unavailable — board data may be stale
            {lastReceivedMs ? ` (last synced ${staleSec}s ago)` : ""}. Core USSD/voice dispatch
            continues unaffected.
          </span>
          <button
            type="button"
            onClick={onRefresh}
            className="inline-flex items-center gap-1 rounded-md border border-t-red/40 bg-panel px-2.5 py-1 text-xs font-bold text-t-red hover:bg-t-red hover:text-white"
          >
            <RefreshCw className="h-3.5 w-3.5" aria-hidden="true" />
            Reconnect now
          </button>
        </div>
      ) : null}

      {suspended ? (
        <div
          role="alert"
          className="border-b border-t-red/30 bg-red-tint px-5 py-2 text-sm font-medium text-t-red"
        >
          Dispatch is suspended: {snapshot?.control?.reason || "Manual coordinator stop active."}
        </div>
      ) : null}

      {!suspended && surge ? (
        <div
          role="status"
          className="border-b border-t-yellow/30 bg-amber-tint px-5 py-2 text-sm font-medium text-t-yellow"
        >
          Surge active — {snapshot?.surge?.waiting ?? 0} waiting incidents,{" "}
          {snapshot?.surge?.available ?? 0} available responders. Queue ordered by severity then T2.
        </div>
      ) : null}

      <header className="border-b border-line bg-panel">
        <div className="mx-auto flex max-w-[1440px] flex-wrap items-center justify-between gap-4 px-5 py-3">
          <div className="flex items-center gap-3">
            <span
              className="inline-flex h-8 w-8 items-center justify-center rounded-lg bg-brand text-xs font-extrabold tracking-tight text-lime"
              aria-hidden="true"
            >
              SD
            </span>
            <div>
              <div className="flex items-center gap-2">
                <span className="text-base font-extrabold tracking-tight text-ink">
                  Sauti Dispatch
                </span>
                <span className="text-xs font-medium text-muted">Coordinator Console</span>
              </div>
              <div className="flex flex-wrap items-center gap-2 text-xs text-muted tabular-nums">
                <span className="inline-flex items-center gap-1.5">
                  <span className={`h-2 w-2 rounded-full ${badge.dot}`} aria-hidden="true" />
                  {badge.label}
                </span>
                <span aria-hidden="true">·</span>
                <span>{formatEAT(snapshot?.generatedAt)}</span>
              </div>
            </div>
          </div>

          <div className="flex items-center gap-2.5">
            <button
              type="button"
              onClick={() => setSoundEnabled((v) => !v)}
              aria-pressed={soundEnabled}
              title={
                soundEnabled ? "Mute escalation chime" : "Enable audible chime for new escalations"
              }
              className={`inline-flex items-center gap-1.5 rounded-lg border px-2.5 py-1.5 text-xs font-semibold transition-colors ${
                soundEnabled
                  ? "border-brand bg-lime-tint text-ink"
                  : "border-line-strong bg-panel text-muted hover:text-ink"
              }`}
            >
              {soundEnabled ? (
                <Volume2 className="h-3.5 w-3.5" aria-hidden="true" />
              ) : (
                <VolumeX className="h-3.5 w-3.5" aria-hidden="true" />
              )}
              <span>{soundEnabled ? "Chime on" : "Chime off"}</span>
            </button>

            <div className="text-right">
              <div className="text-sm font-semibold text-ink">
                {session.display_name || "Staff"}
              </div>
              <div className="text-xs text-muted">
                {session.role ? ROLE_LABELS[session.role] : "Unknown role"}
              </div>
            </div>
            <button
              type="button"
              onClick={onLogout}
              className="inline-flex items-center gap-1.5 rounded-lg border border-line-strong bg-panel px-3 py-1.5 text-sm font-semibold text-ink transition-colors hover:bg-canvas"
            >
              <LogOut className="h-4 w-4" aria-hidden="true" />
              Sign out
            </button>
          </div>
        </div>

        <nav aria-label="Console sections" className="mx-auto max-w-[1440px] px-5">
          <div className="flex gap-1 overflow-x-auto">
            {tabs.map((tab) => {
              const Icon = tab.icon;
              const active = activeTab === tab.id;
              return (
                <button
                  key={tab.id}
                  type="button"
                  onClick={() => onSelectTab(tab.id)}
                  aria-current={active ? "page" : undefined}
                  className={`inline-flex shrink-0 items-center gap-2 border-b-2 px-3.5 py-2.5 text-sm font-semibold transition-colors ${
                    active
                      ? "border-brand text-ink"
                      : "border-transparent text-muted hover:border-line-strong hover:text-ink"
                  }`}
                >
                  <Icon className="h-4 w-4" aria-hidden="true" />
                  <span>{tab.label}</span>
                  {typeof tab.badge === "number" && tab.badge > 0 ? (
                    <span
                      className={`rounded-full px-2 py-0.5 text-xs font-bold tabular-nums ${
                        tab.urgent
                          ? "bg-red-tint text-t-red"
                          : active
                            ? "bg-lime text-brand"
                            : "bg-canvas text-muted"
                      }`}
                    >
                      {tab.badge}
                    </span>
                  ) : null}
                </button>
              );
            })}
          </div>
        </nav>
      </header>

      <main id="main" className="mx-auto max-w-[1440px] px-5 py-5">
        {children}
      </main>
    </div>
  );
}
