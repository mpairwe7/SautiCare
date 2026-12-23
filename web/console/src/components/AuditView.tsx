import { Code, ConnectError } from "@connectrpc/connect";
import { useMutation, useQuery } from "@tanstack/react-query";
import { PauseCircle, PlayCircle, ShieldCheck } from "lucide-react";
import { useState } from "react";
import type { BoardSnapshot } from "../gen/sauti/v1/console_pb";
import { type ConsoleRole, canControlDispatch, canViewRevealLog } from "../lib/auth";
import { consoleClient } from "../lib/client";
import { formatEAT } from "../lib/format";

interface AuditViewProps {
  snapshot: BoardSnapshot | null;
  role: ConsoleRole | undefined;
  onMutated: () => Promise<void>;
}

export function AuditView({ snapshot, role, onMutated }: AuditViewProps) {
  const [reason, setReason] = useState("");
  const [msg, setMsg] = useState<string | null>(null);
  const [stepUpRequired, setStepUpRequired] = useState(false);

  const controlLogQuery = useQuery({
    queryKey: ["control-log", role],
    queryFn: async () => consoleClient.listControlLog({ limit: 100 }),
  });

  const revealLogQuery = useQuery({
    queryKey: ["reveal-log", role],
    queryFn: async () => consoleClient.listRevealLog({ limit: 100 }),
    enabled: canViewRevealLog(role),
  });

  const controlKnown = snapshot?.control !== undefined;
  const suspended = snapshot?.control?.suspended ?? false;

  const toggleMut = useMutation({
    mutationFn: async () => {
      if (!controlKnown) {
        throw new Error("Dispatch state is unavailable; refresh and try again.");
      }
      if (suspended) {
        await consoleClient.resumeDispatch({ reason: reason.trim() });
      } else {
        await consoleClient.suspendDispatch({ reason: reason.trim() });
      }
    },
    onSuccess: () => {
      setReason("");
      setStepUpRequired(false);
      setMsg(suspended ? "Dispatch resumed." : "Dispatch suspended.");
      void controlLogQuery.refetch();
      void onMutated();
    },
    onError: (err) => {
      const needsStepUp = err instanceof ConnectError && err.code === Code.FailedPrecondition;
      setStepUpRequired(needsStepUp);
      setMsg(err instanceof Error ? err.message : "Action refused.");
    },
  });

  return (
    <div className="min-w-0 space-y-5">
      <section className="console-card rounded-xl border border-line bg-panel">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div>
            <h2 className="flex items-center gap-2 text-lg font-bold text-ink">
              <ShieldCheck className="h-4 w-4 text-lime-text" aria-hidden="true" />
              Dispatch control &amp; kill switch
            </h2>
            <p className="text-base text-muted">
              Current state:{" "}
              <strong
                className={!controlKnown ? "text-muted" : suspended ? "text-t-red" : "text-t-green"}
              >
                {!controlKnown ? "Unavailable" : suspended ? "Suspended" : "Active"}
              </strong>
              {snapshot?.control?.reason ? ` — ${snapshot.control.reason}` : ""}
            </p>
          </div>
        </div>

        {canControlDispatch(role) ? (
          <form
            className="mt-4 flex flex-wrap items-center gap-2"
            onSubmit={(e) => {
              e.preventDefault();
              if (controlKnown && reason.trim()) toggleMut.mutate();
            }}
          >
            <input
              type="text"
              required
              disabled={!controlKnown}
              value={reason}
              onChange={(e) => setReason(e.target.value)}
              placeholder={
                !controlKnown
                  ? "Waiting for dispatch state…"
                  : suspended
                    ? "Reason for resuming dispatch"
                    : "Reason for suspending dispatch"
              }
              aria-label="Dispatch control reason"
              className="min-w-0 w-full basis-full rounded-lg border border-line-strong bg-canvas px-3 py-2 text-base text-ink disabled:opacity-50 sm:basis-auto sm:flex-1"
            />
            <button
              type="submit"
              disabled={!controlKnown || !reason.trim() || toggleMut.isPending}
              className={`inline-flex items-center gap-2 rounded-lg px-4 py-2 text-base font-bold disabled:opacity-50 ${
                !controlKnown
                  ? "border border-line-strong bg-canvas text-muted"
                  : suspended
                    ? "bg-brand text-lime"
                    : "border border-t-red bg-red-tint text-t-red hover:bg-t-red hover:text-white"
              }`}
            >
              {!controlKnown ? (
                "State unavailable"
              ) : suspended ? (
                <>
                  <PlayCircle className="h-4 w-4" aria-hidden="true" />
                  Resume dispatch
                </>
              ) : (
                <>
                  <PauseCircle className="h-4 w-4" aria-hidden="true" />
                  Suspend dispatch
                </>
              )}
            </button>
          </form>
        ) : (
          <p className="mt-3 text-base text-muted">
            Your role ({role}) may view the audit log but cannot suspend or resume dispatch.
          </p>
        )}

        {msg ? (
          <p role="status" className="mt-2 text-base font-semibold text-ink">
            {msg}
            {stepUpRequired ? (
              <>
                {" "}
                <a href="/auth/login?step_up=1" className="underline text-t-red hover:text-ink">
                  Re-authenticate via SSO
                </a>
              </>
            ) : null}
          </p>
        ) : null}
      </section>

      <div className="grid min-w-0 gap-5 lg:grid-cols-2">
        <section className="console-card min-w-0 rounded-xl border border-line bg-panel">
          <h2 className="text-lg font-bold text-ink">Control log</h2>
          <div className="mt-3 overflow-x-auto">
            <table className="w-full min-w-[20rem] text-left text-base">
              <thead className="border-b border-line text-muted">
                <tr>
                  <th className="py-2 pr-3 font-semibold">Action</th>
                  <th className="py-2 pr-3 font-semibold">Reason</th>
                  <th className="py-2 font-semibold">Time (EAT)</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-line tabular-nums">
                {controlLogQuery.isLoading ? (
                  <tr>
                    <td colSpan={3} className="py-6 text-center text-muted">
                      Loading control log…
                    </td>
                  </tr>
                ) : controlLogQuery.isError ? (
                  <tr>
                    <td colSpan={3} className="py-6 text-center">
                      <span role="alert" className="text-t-red font-semibold">
                        Unable to load control log.
                      </span>{" "}
                      <button
                        type="button"
                        onClick={() => void controlLogQuery.refetch()}
                        className="ml-2 rounded border border-line-strong px-3 py-2 font-semibold text-ink hover:bg-canvas"
                      >
                        Retry
                      </button>
                    </td>
                  </tr>
                ) : (controlLogQuery.data?.entries.length ?? 0) === 0 ? (
                  <tr>
                    <td colSpan={3} className="py-6 text-center text-muted">
                      No control actions recorded.
                    </td>
                  </tr>
                ) : (
                  controlLogQuery.data?.entries.map((e) => (
                    <tr key={e.id}>
                      <td className="py-2 pr-3 font-mono font-bold text-ink">{e.action}</td>
                      <td className="py-2 pr-3 text-muted">{e.reason}</td>
                      <td className="py-2 text-muted">{formatEAT(e.recordedAt)}</td>
                    </tr>
                  ))
                )}
              </tbody>
            </table>
          </div>
        </section>

        <section className="console-card min-w-0 rounded-xl border border-line bg-panel">
          <h2 className="text-lg font-bold text-ink">Audited phone reveal attempts</h2>
          <p className="mt-1 text-base text-muted">
            Entries commit before decryption; each row confirms authorization and ciphertext
            release, not plaintext display if decryption fails.
          </p>
          {!canViewRevealLog(role) ? (
            <p className="mt-3 text-base text-muted">
              Reveal audit entries are restricted to Coordinator, DPO, PI, and Medical Director
              roles.
            </p>
          ) : (
            <div className="mt-3 overflow-x-auto">
              <table className="w-full min-w-[22rem] text-left text-base">
                <thead className="border-b border-line text-muted">
                  <tr>
                    <th className="py-2 pr-3 font-semibold">Incident</th>
                    <th className="py-2 pr-3 font-semibold">Reason</th>
                    <th className="py-2 pr-3 font-semibold">Staff</th>
                    <th className="py-2 font-semibold">Time (EAT)</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-line tabular-nums">
                  {revealLogQuery.isLoading ? (
                    <tr>
                      <td colSpan={4} className="py-6 text-center text-muted">
                        Loading reveal attempts…
                      </td>
                    </tr>
                  ) : revealLogQuery.isError ? (
                    <tr>
                      <td colSpan={4} className="py-6 text-center">
                        <span role="alert" className="text-t-red font-semibold">
                          Unable to load reveal audit log.
                        </span>{" "}
                        <button
                          type="button"
                          onClick={() => void revealLogQuery.refetch()}
                          className="ml-2 rounded border border-line-strong px-3 py-2 font-semibold text-ink hover:bg-canvas"
                        >
                          Retry
                        </button>
                      </td>
                    </tr>
                  ) : (revealLogQuery.data?.entries.length ?? 0) === 0 ? (
                    <tr>
                      <td colSpan={4} className="py-6 text-center text-muted">
                        No caller phone reveals logged.
                      </td>
                    </tr>
                  ) : (
                    revealLogQuery.data?.entries.map((e) => (
                      <tr key={e.id}>
                        <td className="py-2 pr-3 font-mono font-bold text-ink">{e.reference}</td>
                        <td className="py-2 pr-3">{e.reason}</td>
                        <td className="py-2 pr-3 font-mono text-muted">{e.staffId.slice(0, 8)}</td>
                        <td className="py-2 text-muted">{formatEAT(e.revealedAt)}</td>
                      </tr>
                    ))
                  )}
                </tbody>
              </table>
            </div>
          )}
        </section>
      </div>
    </div>
  );
}
