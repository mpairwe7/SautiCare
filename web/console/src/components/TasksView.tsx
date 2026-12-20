import { useMutation, useQuery } from "@tanstack/react-query";
import { AlertCircle, Clock, ShieldAlert } from "lucide-react";
import { useEffect, useState } from "react";
import { type ConsoleRole, canManageBreach, canManageDSR, canManageFollowUps } from "../lib/auth";
import { consoleClient } from "../lib/client";
import { formatCountdown, formatEATDate } from "../lib/format";

interface TasksViewProps {
  role: ConsoleRole | undefined;
  onMutated: () => void;
}

const CONSENT_OPTIONS = [
  "pending",
  "consented",
  "guardian_permission",
  "assent",
  "declined",
  "withdrawn",
  "late_contact",
  "waiver",
] as const;

const WAIVER_OPTIONS = ["deceased", "untraceable", "unable_to_understand"] as const;
const DSR_TYPES = ["access", "rectification", "erasure", "withdrawal", "objection"] as const;
const BREACH_SEVERITIES = ["low", "medium", "high", "critical"] as const;

const BREACH_NEXT: Record<string, string> = {
  open: "contained",
  contained: "notified_authority",
  notified_authority: "notified_subjects",
  notified_subjects: "closed",
};

export function TasksView({ role, onMutated }: TasksViewProps) {
  const [nowMs, setNowMs] = useState(() => Date.now());
  const [dsrType, setDsrType] = useState<(typeof DSR_TYPES)[number]>("access");
  const [dsrSubject, setDsrSubject] = useState("");
  const [breachCode, setBreachCode] = useState("");
  const [breachSev, setBreachSev] = useState<(typeof BREACH_SEVERITIES)[number]>("medium");
  const [fuIncidentId, setFuIncidentId] = useState("");
  const [fuConsent, setFuConsent] = useState<(typeof CONSENT_OPTIONS)[number]>("consented");
  const [fuWaiver, setFuWaiver] = useState<(typeof WAIVER_OPTIONS)[number]>("untraceable");
  const [notice, setNotice] = useState<string | null>(null);

  useEffect(() => {
    const id = setInterval(() => setNowMs(Date.now()), 30_000);
    return () => clearInterval(id);
  }, []);

  const tasksQuery = useQuery({
    queryKey: ["tasks"],
    queryFn: async () => consoleClient.listTasks({}),
  });

  const invalidate = async () => {
    onMutated();
    await tasksQuery.refetch();
  };

  const consentMut = useMutation({
    mutationFn: async () => {
      await consoleClient.setFollowUpConsent({
        incidentId: fuIncidentId.trim(),
        consentStatus: fuConsent,
        waiverReason: fuConsent === "waiver" ? fuWaiver : "",
      });
    },
    onSuccess: async () => {
      setNotice("Consent state updated.");
      setFuIncidentId("");
      await invalidate();
    },
    onError: (err) => setNotice(err instanceof Error ? err.message : "Consent update rejected."),
  });

  const attemptMut = useMutation({
    mutationFn: async (vars: { incidentId: string; outcome: string }) => {
      await consoleClient.recordFollowUpAttempt({
        incidentId: vars.incidentId,
        outcome: vars.outcome,
        outcomeCode: "",
      });
    },
    onSuccess: async () => {
      setNotice("Follow-up attempt recorded.");
      await invalidate();
    },
    onError: (err) => setNotice(err instanceof Error ? err.message : "Attempt rejected."),
  });

  const createDsrMut = useMutation({
    mutationFn: async () => {
      await consoleClient.createDSR({
        requestType: dsrType,
        incidentId: "",
        subjectRef: dsrSubject.trim(),
      });
    },
    onSuccess: async () => {
      setNotice("DSR opened with statutory 14-day clock.");
      setDsrSubject("");
      await invalidate();
    },
    onError: (err) => setNotice(err instanceof Error ? err.message : "DSR rejected."),
  });

  const advanceDsrMut = useMutation({
    mutationFn: async (vars: { id: string; status: string }) => {
      await consoleClient.advanceDSR({
        id: vars.id,
        status: vars.status,
        resolutionCode: vars.status === "completed" ? "fulfilled" : "",
      });
    },
    onSuccess: async () => {
      setNotice("DSR status updated.");
      await invalidate();
    },
    onError: (err) => setNotice(err instanceof Error ? err.message : "DSR update rejected."),
  });

  const breachMut = useMutation({
    mutationFn: async () => {
      await consoleClient.recordBreach({
        summaryCode: breachCode.trim(),
        severity: breachSev,
      });
    },
    onSuccess: async () => {
      setNotice("Breach recorded with 24h / 48h / 72h / 7d timers.");
      setBreachCode("");
      await invalidate();
    },
    onError: (err) => setNotice(err instanceof Error ? err.message : "Breach rejected."),
  });

  const stageMut = useMutation({
    mutationFn: async (vars: { id: string; status: string }) => {
      await consoleClient.updateBreachStage({ id: vars.id, status: vars.status });
    },
    onSuccess: async () => {
      setNotice("Breach stage advanced.");
      await invalidate();
    },
    onError: (err) => setNotice(err instanceof Error ? err.message : "Breach update rejected."),
  });

  const data = tasksQuery.data;

  return (
    <div className="space-y-6">
      <div className="rounded-xl border border-t-yellow/30 bg-amber-tint px-4 py-3 text-sm text-t-yellow">
        <strong>Tool 4 clinical status: pending.</strong> Follow-up tracking enforces consent-first
        ordering, the 3-attempt cap, and the 48-hour late-contact flag (Scenario 17). No unapproved
        clinical interview script text is displayed or collected.
      </div>

      {notice ? (
        <div
          role="status"
          className="rounded-lg border border-line-strong bg-panel px-4 py-2 text-sm text-ink"
        >
          {notice}
        </div>
      ) : null}

      <section className="rounded-xl border border-line bg-panel p-5">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <h2 className="text-base font-bold text-ink">Tool 4 follow-up queue</h2>
          <span className="text-xs text-muted tabular-nums">
            {data?.followUps.length ?? 0} tracked
          </span>
        </div>

        {canManageFollowUps(role) ? (
          <form
            className="mt-3 flex flex-wrap items-end gap-2 rounded-lg border border-line bg-canvas p-3"
            onSubmit={(e) => {
              e.preventDefault();
              consentMut.mutate();
            }}
          >
            <label className="flex flex-col gap-1 text-xs font-semibold text-muted">
              Incident UUID
              <input
                type="text"
                required
                value={fuIncidentId}
                onChange={(e) => setFuIncidentId(e.target.value)}
                placeholder="0193..."
                className="w-64 rounded-md border border-line-strong bg-panel px-2.5 py-1.5 font-mono text-xs text-ink"
              />
            </label>
            <label className="flex flex-col gap-1 text-xs font-semibold text-muted">
              Consent status
              <select
                value={fuConsent}
                onChange={(e) => setFuConsent(e.target.value as (typeof CONSENT_OPTIONS)[number])}
                className="rounded-md border border-line-strong bg-panel px-2.5 py-1.5 text-xs text-ink"
              >
                {CONSENT_OPTIONS.map((c) => (
                  <option key={c} value={c}>
                    {c}
                  </option>
                ))}
              </select>
            </label>
            {fuConsent === "waiver" ? (
              <label className="flex flex-col gap-1 text-xs font-semibold text-muted">
                Waiver reason
                <select
                  value={fuWaiver}
                  onChange={(e) => setFuWaiver(e.target.value as (typeof WAIVER_OPTIONS)[number])}
                  className="rounded-md border border-line-strong bg-panel px-2.5 py-1.5 text-xs text-ink"
                >
                  {WAIVER_OPTIONS.map((w) => (
                    <option key={w} value={w}>
                      {w}
                    </option>
                  ))}
                </select>
              </label>
            ) : null}
            <button
              type="submit"
              disabled={consentMut.isPending}
              className="rounded-md bg-brand px-3 py-1.5 text-xs font-bold text-lime disabled:opacity-50"
            >
              Record consent
            </button>
          </form>
        ) : null}

        <div className="mt-4 overflow-x-auto">
          <table className="w-full min-w-[680px] text-left text-xs">
            <thead className="border-b border-line text-muted">
              <tr>
                <th className="py-2 pr-3 font-semibold">Reference</th>
                <th className="py-2 pr-3 font-semibold">Consent</th>
                <th className="py-2 pr-3 font-semibold">Status</th>
                <th className="py-2 pr-3 font-semibold">Attempts</th>
                <th className="py-2 pr-3 font-semibold">Flags</th>
                <th className="py-2 font-semibold">Actions</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-line tabular-nums">
              {tasksQuery.isLoading ? (
                <tr>
                  <td colSpan={6} className="py-6 text-center text-muted">
                    Loading follow-up queue…
                  </td>
                </tr>
              ) : tasksQuery.isError ? (
                <tr>
                  <td colSpan={6} className="py-6 text-center">
                    <span role="alert" className="font-semibold text-t-red">
                      Unable to load follow-up records.
                    </span>{" "}
                    <button
                      type="button"
                      onClick={() => void tasksQuery.refetch()}
                      className="ml-2 rounded border border-line-strong px-2 py-0.5 font-semibold text-ink hover:bg-canvas"
                    >
                      Retry
                    </button>
                  </td>
                </tr>
              ) : (data?.followUps.length ?? 0) === 0 ? (
                <tr>
                  <td colSpan={6} className="py-6 text-center text-muted">
                    No follow-up records queued yet.
                  </td>
                </tr>
              ) : (
                data?.followUps.map((f) => {
                  const allowedComplete =
                    f.consentStatus === "consented" ||
                    f.consentStatus === "guardian_permission" ||
                    f.consentStatus === "assent";
                  const blocked =
                    f.status === "withdrawn" ||
                    f.consentStatus === "withdrawn" ||
                    f.status === "completed" ||
                    f.status === "declined" ||
                    f.status === "untraceable" ||
                    f.attemptCount >= 3;
                  return (
                    <tr key={f.incidentId}>
                      <td className="py-2.5 pr-3 font-mono font-bold text-ink">{f.reference}</td>
                      <td className="py-2.5 pr-3">{f.consentStatus}</td>
                      <td className="py-2.5 pr-3 font-semibold">{f.status}</td>
                      <td className="py-2.5 pr-3">{f.attemptCount} / 3</td>
                      <td className="py-2.5 pr-3">
                        {f.lateContact ? (
                          <span className="rounded-full bg-amber-tint px-2 py-0.5 font-bold text-t-yellow">
                            &gt;48h late
                          </span>
                        ) : (
                          "—"
                        )}
                      </td>
                      <td className="py-2.5">
                        {canManageFollowUps(role) && !blocked ? (
                          <div className="flex flex-wrap gap-1.5">
                            <button
                              type="button"
                              disabled={attemptMut.isPending}
                              onClick={() =>
                                attemptMut.mutate({
                                  incidentId: f.incidentId,
                                  outcome: "no_answer",
                                })
                              }
                              className="rounded border border-line-strong px-2 py-1 font-semibold hover:bg-canvas disabled:cursor-not-allowed disabled:opacity-40"
                            >
                              No answer
                            </button>
                            <button
                              type="button"
                              disabled={attemptMut.isPending}
                              onClick={() =>
                                attemptMut.mutate({ incidentId: f.incidentId, outcome: "reached" })
                              }
                              className="rounded border border-line-strong px-2 py-1 font-semibold hover:bg-canvas disabled:cursor-not-allowed disabled:opacity-40"
                            >
                              Reached
                            </button>
                            <button
                              type="button"
                              disabled={!allowedComplete || attemptMut.isPending}
                              onClick={() =>
                                attemptMut.mutate({
                                  incidentId: f.incidentId,
                                  outcome: "completed",
                                })
                              }
                              title={allowedComplete ? "Mark completed" : "Grant consent first"}
                              className="rounded bg-brand px-2 py-1 font-bold text-lime disabled:cursor-not-allowed disabled:opacity-40"
                            >
                              Complete
                            </button>
                          </div>
                        ) : null}
                      </td>
                    </tr>
                  );
                })
              )}
            </tbody>
          </table>
        </div>
      </section>

      <div className="grid gap-5 lg:grid-cols-2">
        <section className="rounded-xl border border-line bg-panel p-5">
          <div className="flex items-center justify-between gap-2">
            <h2 className="flex items-center gap-2 text-base font-bold text-ink">
              <Clock className="h-4 w-4 text-t-pending" aria-hidden="true" />
              Data-Subject Requests (14d)
            </h2>
            <span className="text-xs text-muted tabular-nums">{data?.dsrs.length ?? 0} total</span>
          </div>

          {canManageDSR(role) ? (
            <form
              className="mt-3 flex flex-wrap items-end gap-2 rounded-lg border border-line bg-canvas p-3"
              onSubmit={(e) => {
                e.preventDefault();
                createDsrMut.mutate();
              }}
            >
              <label className="flex flex-col gap-1 text-xs font-semibold text-muted">
                Type
                <select
                  value={dsrType}
                  onChange={(e) => setDsrType(e.target.value as (typeof DSR_TYPES)[number])}
                  className="rounded-md border border-line-strong bg-panel px-2 py-1.5 text-xs text-ink"
                >
                  {DSR_TYPES.map((t) => (
                    <option key={t} value={t}>
                      {t}
                    </option>
                  ))}
                </select>
              </label>
              <label className="flex flex-1 flex-col gap-1 text-xs font-semibold text-muted">
                Opaque subject ref (no phone/name)
                <input
                  type="text"
                  required
                  pattern="[a-zA-Z0-9][a-zA-Z0-9_.:-]{0,63}"
                  value={dsrSubject}
                  onChange={(e) => setDsrSubject(e.target.value)}
                  placeholder="SUBJ-2026-001"
                  className="rounded-md border border-line-strong bg-panel px-2.5 py-1.5 font-mono text-xs text-ink"
                />
              </label>
              <button
                type="submit"
                disabled={createDsrMut.isPending}
                className="rounded-md bg-brand px-3 py-1.5 text-xs font-bold text-lime disabled:opacity-50"
              >
                Open DSR
              </button>
            </form>
          ) : null}

          <div className="mt-4 space-y-2">
            {tasksQuery.isLoading ? (
              <p className="py-4 text-center text-xs text-muted">Loading DSR entries…</p>
            ) : tasksQuery.isError ? (
              <p className="py-4 text-center text-xs">
                <span role="alert" className="font-semibold text-t-red">
                  Unable to load DSR entries.
                </span>{" "}
                <button
                  type="button"
                  onClick={() => void tasksQuery.refetch()}
                  className="ml-2 rounded border border-line-strong px-2 py-0.5 font-semibold text-ink hover:bg-canvas"
                >
                  Retry
                </button>
              </p>
            ) : (data?.dsrs.length ?? 0) === 0 ? (
              <p className="py-4 text-center text-xs text-muted">No DSR entries recorded.</p>
            ) : (
              data?.dsrs.map((d) => {
                const cd = formatCountdown(d.dueAt, nowMs);
                const closed = d.status === "completed" || d.status === "rejected";
                const nextStatus =
                  d.status === "received"
                    ? "verifying"
                    : d.status === "verifying"
                      ? "in_progress"
                      : d.status === "in_progress"
                        ? "completed"
                        : null;
                return (
                  <div
                    key={d.id}
                    className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-line p-3 text-xs"
                  >
                    <div>
                      <div className="font-mono font-bold text-ink">
                        {d.subjectRef} · {d.requestType}
                      </div>
                      <div className="text-muted tabular-nums">
                        {d.status} · Due {formatEATDate(d.dueAt)} ·{" "}
                        <span className={cd.overdue && !closed ? "font-bold text-t-red" : ""}>
                          {closed ? "closed" : cd.label}
                        </span>
                      </div>
                    </div>
                    {canManageDSR(role) && nextStatus ? (
                      <button
                        type="button"
                        onClick={() => advanceDsrMut.mutate({ id: d.id, status: nextStatus })}
                        className="rounded border border-line-strong px-2.5 py-1 font-semibold hover:bg-canvas"
                      >
                        Move to {nextStatus}
                      </button>
                    ) : null}
                  </div>
                );
              })
            )}
          </div>
        </section>

        <section className="rounded-xl border border-line bg-panel p-5">
          <div className="flex items-center justify-between gap-2">
            <h2 className="flex items-center gap-2 text-base font-bold text-ink">
              <ShieldAlert className="h-4 w-4 text-t-red" aria-hidden="true" />
              Breach register (R12)
            </h2>
            <span className="text-xs text-muted tabular-nums">
              {data?.breaches.length ?? 0} total
            </span>
          </div>

          {canManageBreach(role) ? (
            <form
              className="mt-3 flex flex-wrap items-end gap-2 rounded-lg border border-line bg-canvas p-3"
              onSubmit={(e) => {
                e.preventDefault();
                breachMut.mutate();
              }}
            >
              <label className="flex flex-1 flex-col gap-1 text-xs font-semibold text-muted">
                Coded summary (no PII)
                <input
                  type="text"
                  required
                  pattern="[a-zA-Z0-9][a-zA-Z0-9_.:-]{0,63}"
                  value={breachCode}
                  onChange={(e) => setBreachCode(e.target.value)}
                  placeholder="BR-2026-001"
                  className="rounded-md border border-line-strong bg-panel px-2.5 py-1.5 font-mono text-xs text-ink"
                />
              </label>
              <label className="flex flex-col gap-1 text-xs font-semibold text-muted">
                Severity
                <select
                  value={breachSev}
                  onChange={(e) =>
                    setBreachSev(e.target.value as (typeof BREACH_SEVERITIES)[number])
                  }
                  className="rounded-md border border-line-strong bg-panel px-2 py-1.5 text-xs text-ink"
                >
                  {BREACH_SEVERITIES.map((s) => (
                    <option key={s} value={s}>
                      {s}
                    </option>
                  ))}
                </select>
              </label>
              <button
                type="submit"
                disabled={breachMut.isPending}
                className="rounded-md bg-brand px-3 py-1.5 text-xs font-bold text-lime disabled:opacity-50"
              >
                Log breach
              </button>
            </form>
          ) : null}

          <div className="mt-4 space-y-2">
            {tasksQuery.isLoading ? (
              <p className="py-4 text-center text-xs text-muted">Loading breach register…</p>
            ) : tasksQuery.isError ? (
              <p className="py-4 text-center text-xs">
                <span role="alert" className="font-semibold text-t-red">
                  Unable to load breach records.
                </span>{" "}
                <button
                  type="button"
                  onClick={() => void tasksQuery.refetch()}
                  className="ml-2 rounded border border-line-strong px-2 py-0.5 font-semibold text-ink hover:bg-canvas"
                >
                  Retry
                </button>
              </p>
            ) : (data?.breaches.length ?? 0) === 0 ? (
              <p className="py-4 text-center text-xs text-muted">No breach records logged.</p>
            ) : (
              data?.breaches.map((b) => {
                const next = BREACH_NEXT[b.status];
                const d24 = formatCountdown(b.due24h, nowMs);
                const d48 = formatCountdown(b.due48h, nowMs);
                const d72 = formatCountdown(b.due72h, nowMs);
                return (
                  <div key={b.id} className="space-y-1.5 rounded-lg border border-line p-3 text-xs">
                    <div className="flex items-center justify-between gap-2">
                      <span className="font-mono font-bold text-ink">
                        {b.summaryCode} · {b.severity.toUpperCase()}
                      </span>
                      <span className="rounded-full bg-canvas px-2 py-0.5 font-semibold">
                        {b.status}
                      </span>
                    </div>
                    <div className="flex flex-wrap gap-3 text-muted tabular-nums">
                      <span
                        className={d24.overdue && b.status === "open" ? "text-t-red font-bold" : ""}
                      >
                        24h: {d24.label}
                      </span>
                      <span
                        className={
                          d48.overdue && b.status !== "closed" ? "text-t-red font-bold" : ""
                        }
                      >
                        48h: {d48.label}
                      </span>
                      <span
                        className={
                          d72.overdue && b.status !== "closed" ? "text-t-red font-bold" : ""
                        }
                      >
                        72h: {d72.label}
                      </span>
                      <span>7d due: {formatEATDate(b.due7d)}</span>
                    </div>
                    {canManageBreach(role) && next ? (
                      <button
                        type="button"
                        onClick={() => stageMut.mutate({ id: b.id, status: next })}
                        className="mt-1 rounded border border-line-strong px-2.5 py-1 font-semibold hover:bg-canvas"
                      >
                        Advance to {next}
                      </button>
                    ) : null}
                  </div>
                );
              })
            )}
          </div>
        </section>
      </div>

      {(data?.expiringResponders.length ?? 0) > 0 ? (
        <section className="rounded-xl border border-line bg-panel p-5">
          <h2 className="flex items-center gap-2 text-base font-bold text-ink">
            <AlertCircle className="h-4 w-4 text-t-yellow" aria-hidden="true" />
            Expiring certifications / insurance (&lt; 30 days)
          </h2>
          <div className="mt-3 flex flex-wrap gap-2 text-xs tabular-nums">
            {data?.expiringResponders.map((r) => (
              <span
                key={r.id}
                className="rounded-lg border border-t-yellow/30 bg-amber-tint px-3 py-1.5 font-semibold text-t-yellow"
              >
                {r.role} · {r.ward} · Cert {formatEATDate(r.certifiedUntil)} · Ins{" "}
                {formatEATDate(r.insuredUntil)}
              </span>
            ))}
          </div>
        </section>
      ) : null}
    </div>
  );
}
