import { Activity, BarChart3, ClipboardCheck, LogOut, ShieldCheck, Users } from "lucide-react";
import type { ReactNode } from "react";
import type { BoardSnapshot } from "../gen/sauti/v1/console_pb";
import { type AuthSession, ROLE_LABELS } from "../lib/auth";
import { formatEAT } from "../lib/format";
import type { StreamStatus } from "../lib/stream";

export type ConsoleTab = "board" | "tasks" | "responders" | "audit" | "reports";

interface ShellProps {
  session: AuthSession;
  snapshot: BoardSnapshot | null;
  streamStatus: StreamStatus;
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

export function Shell({
  session,
  snapshot,
  streamStatus,
  activeTab,
  onSelectTab,
  onLogout,
  children,
}: ShellProps) {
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
      badge: snapshot?.incidents.length ?? 0,
    },
    {
      id: "tasks",
      label: "Tasks & Tool 4",
      icon: ClipboardCheck,
      badge: openTasks,
      urgent: (counts?.dsrsOverdue ?? 0) > 0 || (counts?.breachesOpen ?? 0) > 0,
    },
    { id: "responders", label: "Responders", icon: Users },
    { id: "audit", label: "Audit & Control", icon: ShieldCheck },
    { id: "reports", label: "MoH & Financing", icon: BarChart3 },
  ];

  const badge = STREAM_BADGE[streamStatus];
  const suspended = Boolean(snapshot?.control?.suspended);
  const surge = Boolean(snapshot?.surge?.surge);

  return (
    <div className="min-h-screen bg-canvas text-ink">
      <a href="#main" className="skip-link">
        Skip to workspace
      </a>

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

          <div className="flex items-center gap-3">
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
