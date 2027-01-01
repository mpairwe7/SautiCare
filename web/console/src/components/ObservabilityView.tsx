import { useQuery } from "@tanstack/react-query";
import type { BoardSnapshot } from "../gen/sauti/v1/console_pb";
import { type ConsoleRole, canViewOpsSecurity } from "../lib/auth";
import { STREAM_LABELS, type StreamStatus } from "../lib/stream";
import { Panel } from "../ui/Panel";
import { QueryState } from "../ui/QueryState";
import { Stat, StatGrid } from "../ui/Stat";
import { StartGatesPanel, type StartGatesSnapshot } from "./StartGates";

interface ObservabilityViewProps {
  snapshot: BoardSnapshot | null;
  role: ConsoleRole | undefined;
  streamStatus: StreamStatus;
}

interface OpsSnapshot extends StartGatesSnapshot {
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

const OPS_ANSWER_WITHIN_MS = 15_000;

export function ObservabilityView({ snapshot, role, streamStatus }: ObservabilityViewProps) {
  const opsQuery = useQuery({
    queryKey: ["ops-snapshot", role],
    queryFn: async () => {
      const res = await fetch("/api/v1/ops/snapshot", {
        credentials: "same-origin",
        headers: { Accept: "application/json" },
        // One that hangs would also hold back every later reading.
        signal: AbortSignal.timeout(OPS_ANSWER_WITHIN_MS),
      });
      if (!res.ok) {
        throw new Error(`ops snapshot failed (${res.status})`);
      }
      return (await res.json()) as OpsSnapshot;
    },
    refetchInterval: 10_000,
  });

  const { console: rpc, security } = opsQuery.data ?? {};
  const unacked = snapshot?.taskCounts?.unackedEscalations ?? snapshot?.escalations.length ?? null;
  const surge = snapshot?.surge;
  const dispatch = snapshot?.control
    ? snapshot.control.suspended
      ? "Suspended"
      : "Active"
    : "Unavailable";

  return (
    <div className="min-w-0 space-y-5">
      <QueryState
        query={opsQuery}
        loading="Loading start gates…"
        failed="Unable to load start gates."
      >
        <StartGatesPanel gates={opsQuery.data} />
      </QueryState>

      <Panel
        title="Operational reliability"
        description="Observed dispatch and console signals only (Model Card §6). No modelled health impact. Caller numbers never appear here. Audit ledger review stays on Audit & Control."
      >
        <StatGrid label="Dispatch signals">
          <Stat
            label="Unacknowledged escalations"
            value={unacked}
            tone={unacked ? "red" : "neutral"}
          />
          <Stat
            label="Surge waiting / available"
            value={surge ? `${surge.waiting} / ${surge.available}` : null}
          />
          <Stat
            label="Dispatch"
            value={dispatch}
            tone={dispatch === "Suspended" ? "red" : "neutral"}
          />
          <Stat label="Board connection" value={STREAM_LABELS[streamStatus]} />
        </StatGrid>
      </Panel>

      <Panel title="Console process">
        <QueryState
          query={opsQuery}
          loading="Loading console process signals…"
          failed="Unable to load console process signals."
        >
          <StatGrid label="Console process signals">
            <Stat label="Console RPC requests" value={rpc?.rpc_requests ?? null} />
            <Stat
              label="Console RPC errors"
              value={rpc?.rpc_errors ?? null}
              tone={rpc?.rpc_errors ? "red" : "neutral"}
            />
            <Stat label="Active board streams" value={rpc?.active_streams ?? null} />
          </StatGrid>
        </QueryState>
      </Panel>

      {!canViewOpsSecurity(role) ? (
        <p className="text-muted">
          Access-failure and phone-reveal counters are restricted to Coordinator, DPO, PI, and
          Medical Director roles.
        </p>
      ) : security ? (
        <Panel
          title="Access and reveal telemetry"
          description="Counts only. Reveal audit rows stay on Audit & Control for roles allowed to list them."
        >
          <StatGrid label="Access and reveal counts">
            <Stat label="Auth failures" value={security.auth_failures} />
            <Stat label="Rate limited" value={security.rate_limited} />
            <Stat label="Phone reveal attempts" value={security.phone_reveals} />
          </StatGrid>
        </Panel>
      ) : null}
    </div>
  );
}
