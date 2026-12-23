import { useQuery } from "@tanstack/react-query";
import type { BoardSnapshot } from "../gen/sauti/v1/console_pb";
import { type ConsoleRole, canViewOpsSecurity } from "../lib/auth";

interface ObservabilityViewProps {
  snapshot: BoardSnapshot | null;
  role: ConsoleRole | undefined;
  streamStatus: string;
}

interface OpsSnapshot {
  observed_only: boolean;
  modelled_health_impact: boolean;
  audit_pipeline_separate: boolean;
  console?: {
    rpc_requests: number;
    rpc_errors: number;
    http_requests: number;
    http_errors: number;
    active_streams: number;
    http_inflight: number;
  };
  security?: {
    auth_failures: number;
    rate_limited: number;
    phone_reveals: number;
  };
}

function MetricCard({ label, value }: { label: string; value: string | number }) {
  return (
    <div className="console-card min-w-0 rounded-xl border border-line bg-panel">
      <div className="text-sm font-semibold text-muted">{label}</div>
      <div className="mt-1 text-2xl font-bold text-ink tabular-nums">{value}</div>
    </div>
  );
}

export function ObservabilityView({ snapshot, role, streamStatus }: ObservabilityViewProps) {
  const opsQuery = useQuery({
    queryKey: ["ops-snapshot", role],
    queryFn: async () => {
      const res = await fetch("/api/v1/ops/snapshot", {
        credentials: "same-origin",
        headers: { Accept: "application/json" },
      });
      if (!res.ok) {
        throw new Error(`ops snapshot failed (${res.status})`);
      }
      return (await res.json()) as OpsSnapshot;
    },
    refetchInterval: 10_000,
  });

  const unacked = snapshot?.taskCounts?.unackedEscalations ?? snapshot?.escalations.length ?? 0;
  const waiting = snapshot?.surge?.waiting ?? 0;
  const available = snapshot?.surge?.available ?? 0;
  const suspended = snapshot?.control?.suspended;
  const ops = opsQuery.data;
  const showSecurity = canViewOpsSecurity(role);

  return (
    <div className="min-w-0 space-y-5">
      <section className="console-card rounded-xl border border-line bg-panel">
        <h2 className="text-lg font-bold text-ink">Operational reliability</h2>
        <p className="mt-1 text-base text-muted">
          Observed dispatch and console signals only (Model Card §6). No modelled health impact.
          Caller numbers never appear here. Audit ledger review stays on Audit &amp; Control.
        </p>
      </section>

      <div className="grid grid-cols-1 gap-3 min-[24.375rem]:grid-cols-2 lg:grid-cols-4">
        <MetricCard label="Unacknowledged escalations" value={unacked} />
        <MetricCard label="Surge waiting / available" value={`${waiting} / ${available}`} />
        <MetricCard
          label="Dispatch"
          value={!snapshot?.control ? "Unavailable" : suspended ? "Suspended" : "Active"}
        />
        <MetricCard label="Live stream" value={streamStatus} />
      </div>

      {opsQuery.isLoading ? (
        <p className="text-sm text-muted">Loading console process signals…</p>
      ) : opsQuery.isError ? (
        <div role="alert" className="console-card rounded-xl border border-line bg-panel text-base">
          <span className="font-semibold text-t-red">Unable to load console process signals.</span>{" "}
          <button
            type="button"
            onClick={() => void opsQuery.refetch()}
            className="ml-2 rounded border border-line-strong px-3 py-2 text-base font-semibold text-ink hover:bg-canvas"
          >
            Retry
          </button>
        </div>
      ) : ops?.console ? (
        <div className="grid grid-cols-1 gap-3 min-[24.375rem]:grid-cols-2 lg:grid-cols-3">
          <MetricCard label="Console RPC requests" value={ops.console.rpc_requests} />
          <MetricCard label="Console RPC errors" value={ops.console.rpc_errors} />
          <MetricCard label="Active board streams" value={ops.console.active_streams} />
        </div>
      ) : null}

      {showSecurity ? (
        ops?.security ? (
          <section className="console-card rounded-xl border border-line bg-panel">
            <h3 className="text-base font-bold text-ink">Access and reveal telemetry</h3>
            <p className="mt-1 text-base text-muted">
              Counts only. Reveal audit rows stay on Audit &amp; Control for roles allowed to list
              them.
            </p>
            <div className="mt-3 grid grid-cols-1 gap-3 sm:grid-cols-3">
              <MetricCard label="Auth failures" value={ops.security.auth_failures} />
              <MetricCard label="Rate limited" value={ops.security.rate_limited} />
              <MetricCard label="Phone reveal attempts" value={ops.security.phone_reveals} />
            </div>
          </section>
        ) : null
      ) : (
        <p className="text-base text-muted">
          Access-failure and phone-reveal counters are restricted to Coordinator, DPO, PI, and
          Medical Director roles.
        </p>
      )}
    </div>
  );
}
