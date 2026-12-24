import { useMutation, useQuery } from "@tanstack/react-query";
import { AlertCircle, Clock, PhoneCall, ShieldAlert } from "lucide-react";
import { useEffect, useState } from "react";
import {
  type ConsoleRole,
  canManageBreach,
  canManageDSR,
  canManageFollowUps,
  canViewBreaches,
  canViewDSRs,
  canViewFollowUps,
} from "../lib/auth";
import { consoleClient } from "../lib/client";
import { formatCountdown, formatEAT, formatEATDate, severityMeta } from "../lib/format";
import { IncidentDrawer } from "./IncidentDrawer";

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
const DSR_TYPES = [
  "access",
  "rectification",
  "erasure",
  "withdrawal",
  "objection",
  "reconsideration",
] as const;
const BREACH_SEVERITIES = ["low", "medium", "high", "critical"] as const;
const SUBJECT_NOTICE_DIRECTIVES = [
  { value: "", label: "Directive unset" },
  { value: "pending_pdpo", label: "Pending PDPO direction" },
  { value: "directed_notify", label: "PDPO directed notify subjects" },
  { value: "directed_no_notify", label: "PDPO directed no subject notice" },
] as const;

const BREACH_NEXT: Record<string, string> = {
  open: "contained",
  contained: "notified_authority",
  notified_authority: "notified_subjects",
  notified_subjects: "closed",
};

export function TasksView({ role, onMutated }: TasksViewProps) {
  const [nowMs, setNowMs] = useState(() => Date.now());
  const [selectedIncidentId, setSelectedIncidentId] = useState<string | null>(null);
  const [dsrType, setDsrType] = useState<(typeof DSR_TYPES)[number]>("access");
  const [dsrSubject, setDsrSubject] = useState("");
  const [dsrIncidentId, setDsrIncidentId] = useState("");
  const [dsrResolutions, setDsrResolutions] = useState<Record<string, string>>({});
  const [breachCode, setBreachCode] = useState("");
  const [breachSev, setBreachSev] = useState<(typeof BREACH_SEVERITIES)[number]>("medium");
  const [breachForm7Refs, setBreachForm7Refs] = useState<Record<string, string>>({});
  const [breachDirectives, setBreachDirectives] = useState<Record<string, string>>({});
  const [fuIncidentId, setFuIncidentId] = useState("");
  const [fuConsent, setFuConsent] = useState<(typeof CONSENT_OPTIONS)[number]>("consented");
  const [fuWaiver, setFuWaiver] = useState<(typeof WAIVER_OPTIONS)[number]>("untraceable");
  const [fuOutcomeCodes, setFuOutcomeCodes] = useState<Record<string, string>>({});
  const [notice, setNotice] = useState<string | null>(null);

  useEffect(() => {
    const id = setInterval(() => setNowMs(Date.now()), 30_000);
    return () => clearInterval(id);
  }, []);

  const tasksQuery = useQuery({
    queryKey: ["tasks", role],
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
    mutationFn: async (vars: { incidentId: string; outcome: string; outcomeCode: string }) => {
      await consoleClient.recordFollowUpAttempt({
        incidentId: vars.incidentId,
        outcome: vars.outcome,
        outcomeCode: vars.outcomeCode.trim(),
      });
    },
    onSuccess: async (_data, vars) => {
      setNotice("Follow-up attempt recorded.");
      setFuOutcomeCodes((prev) => {
        const next = { ...prev };
        delete next[vars.incidentId];
        return next;
      });
      await invalidate();
    },
    onError: (err) => setNotice(err instanceof Error ? err.message : "Attempt rejected."),
  });

  const createDsrMut = useMutation({
    mutationFn: async () => {
      await consoleClient.createDSR({
        requestType: dsrType,
        incidentId: dsrIncidentId.trim(),
        subjectRef: dsrSubject.trim(),
      });
    },
    onSuccess: async () => {
      setNotice("DSR opened with statutory 14-day clock.");
      setDsrSubject("");
      setDsrIncidentId("");
      await invalidate();
    },
    onError: (err) => setNotice(err instanceof Error ? err.message : "DSR rejected."),
  });

  const advanceDsrMut = useMutation({
    mutationFn: async (vars: { id: string; status: string; resolutionCode: string }) => {
      const defaultRes =
        vars.status === "completed" ? "fulfilled" : vars.status === "rejected" ? "rejected" : "";
      await consoleClient.advanceDSR({
        id: vars.id,
        status: vars.status,
        resolutionCode: vars.resolutionCode.trim() || defaultRes,
      });
    },
    onSuccess: async (_data, vars) => {
      setNotice("DSR status updated.");
      setDsrResolutions((prev) => {
        const next = { ...prev };
        delete next[vars.id];
        return next;
      });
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
      setNotice(
        "Breach recorded — notify PDPO immediately (DPPA 2019 §23 Form 7) alongside internal 24h / 48h / 72h / 7d timers.",
      );
      setBreachCode("");
      await invalidate();
    },
    onError: (err) => setNotice(err instanceof Error ? err.message : "Breach rejected."),
  });

  const stageMut = useMutation({
    mutationFn: async (vars: {
      id: string;
      status: string;
      pdpoForm7Ref: string;
      subjectNoticeDirective: string;
    }) => {
      await consoleClient.updateBreachStage({
        id: vars.id,
        status: vars.status,
        pdpoForm7Ref: vars.pdpoForm7Ref.trim(),
        subjectNoticeDirective: vars.subjectNoticeDirective,
      });
    },
    onSuccess: async () => {
      setNotice("Breach stage updated.");
      await invalidate();
    },
    onError: (err) => setNotice(err instanceof Error ? err.message : "Breach update rejected."),
  });

  const data = tasksQuery.data;

  return (
    <div className="min-w-0 space-y-6">
      <div className="rounded-xl border border-t-yellow/30 bg-amber-tint px-4 py-3 text-base text-t-yellow">
        <strong>Tool 4 clinical status: pending.</strong> Follow-up tracking enforces consent-first
        ordering, the 3-attempt cap, and the 48-hour late-contact flag (Scenario 17). No unapproved
        clinical interview script text is displayed or collected.
      </div>

      {notice ? (
        <div
          role="status"
          className="rounded-lg border border-line-strong bg-panel px-4 py-3 text-base text-ink"
        >
          {notice}
        </div>
      ) : null}

      <section
        className={`console-card rounded-xl border ${
          (data?.locationCallbacks.length ?? 0) > 0
            ? "border-t-red/40 bg-red-tint/40"
            : "border-line bg-panel"
        }`}
      >
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h2 className="flex items-center gap-2 text-lg font-bold text-ink">
            <PhoneCall className="h-4 w-4 text-t-red" aria-hidden="true" />
            Location callbacks needed
          </h2>
          <span className="text-sm font-semibold text-muted tabular-nums">
            {data?.locationCallbacks.length ?? 0} unlocated
          </span>
        </div>
        <p className="mt-1 text-base text-muted">
          Incidents flagged <code className="font-mono">needs_location_callback</code> require an
          audited coordinator callback to confirm ward or landmark before dispatch.
        </p>

        <div className="mt-3 space-y-2">
          {tasksQuery.isLoading ? (
            <p className="py-3 text-center text-sm text-muted">Checking unlocated callbacks…</p>
          ) : tasksQuery.isError ? (
            <p className="py-3 text-center text-sm">
              <span role="alert" className="font-semibold text-t-red">
                Unable to load location callback queue.
              </span>{" "}
              <button
                type="button"
                onClick={() => void tasksQuery.refetch()}
                className="ml-2 rounded border border-line-strong px-3 py-2 font-semibold text-ink hover:bg-canvas"
              >
                Retry
              </button>
            </p>
          ) : (data?.locationCallbacks.length ?? 0) === 0 ? (
            <p className="py-2 text-base text-muted">
              No active incidents are waiting for a location callback.
            </p>
          ) : (
            data?.locationCallbacks.map((cb) => {
              const sev = severityMeta(cb.severity);
              return (
                <div
                  key={cb.incidentId}
                  className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-t-red/30 bg-panel px-3 py-2.5 text-sm"
                >
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="font-mono font-bold text-ink">{cb.reference}</span>
                    <span className={`rounded-full px-2 py-0.5 text-sm font-bold ${sev.className}`}>
                      {sev.label}
                    </span>
                    <span className="text-muted tabular-nums">Reported {formatEAT(cb.t1)}</span>
                  </div>
                  <button
                    type="button"
                    onClick={() => setSelectedIncidentId(cb.incidentId)}
                    className="rounded-md bg-brand px-3 py-2 text-base font-bold text-lime hover:bg-brand/90"
                  >
                    Open incident
                  </button>
                </div>
              );
            })
          )}
        </div>
      </section>

      {canViewFollowUps(role) ? (
        <section className="console-card rounded-xl border border-line bg-panel">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <h2 className="text-lg font-bold text-ink">Tool 4 follow-up queue</h2>
            <span className="text-sm text-muted tabular-nums">
              {data?.followUps.length ?? 0} tracked
            </span>
          </div>

          {canManageFollowUps(role) ? (
            <form
              className="mt-3 flex flex-col gap-3 rounded-lg border border-line bg-canvas p-3 sm:flex-row sm:flex-wrap sm:items-end"
              onSubmit={(e) => {
                e.preventDefault();
                consentMut.mutate();
              }}
            >
              <label className="flex flex-col gap-1 text-sm font-semibold text-muted">
                Incident UUID
                <input
                  type="text"
                  required
                  value={fuIncidentId}
                  onChange={(e) => setFuIncidentId(e.target.value)}
                  placeholder="0193..."
                  className="w-full min-w-0 rounded-md border border-line-strong bg-panel px-3 py-2 font-mono text-base text-ink sm:w-64"
                />
              </label>
              <label className="flex flex-col gap-1 text-sm font-semibold text-muted">
                Consent status
                <select
                  value={fuConsent}
                  onChange={(e) => setFuConsent(e.target.value as (typeof CONSENT_OPTIONS)[number])}
                  className="rounded-md border border-line-strong bg-panel px-3 py-2 text-base text-ink"
                >
                  {CONSENT_OPTIONS.map((c) => (
                    <option key={c} value={c}>
                      {c}
                    </option>
                  ))}
                </select>
              </label>
              {fuConsent === "waiver" ? (
                <label className="flex flex-col gap-1 text-sm font-semibold text-muted">
                  Waiver reason
                  <select
                    value={fuWaiver}
                    onChange={(e) => setFuWaiver(e.target.value as (typeof WAIVER_OPTIONS)[number])}
                    className="rounded-md border border-line-strong bg-panel px-3 py-2 text-base text-ink"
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
                className="rounded-md bg-brand px-3 py-2 text-base font-bold text-lime disabled:opacity-50"
              >
                Record consent
              </button>
            </form>
          ) : null}

          {tasksQuery.isLoading ? (
            <p className="mt-4 py-6 text-center text-sm text-muted">Loading follow-up queue…</p>
          ) : tasksQuery.isError ? (
            <p className="mt-4 py-6 text-center text-sm">
              <span role="alert" className="font-semibold text-t-red">
                Unable to load follow-up records.
              </span>{" "}
              <button
                type="button"
                onClick={() => void tasksQuery.refetch()}
                className="ml-2 rounded border border-line-strong px-3 py-2 font-semibold text-ink hover:bg-canvas"
              >
                Retry
              </button>
            </p>
          ) : (data?.followUps.length ?? 0) === 0 ? (
            <p className="mt-4 py-6 text-center text-sm text-muted">
              No follow-up records queued yet.
            </p>
          ) : (
            <div className="mt-4 overflow-x-auto">
              <table className="w-full min-w-[42rem] text-left text-base">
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
                  {data?.followUps.map((f) => {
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
                            <div className="flex flex-wrap items-center gap-1.5">
                              <input
                                type="text"
                                value={fuOutcomeCodes[f.incidentId] ?? ""}
                                onChange={(e) =>
                                  setFuOutcomeCodes((prev) => ({
                                    ...prev,
                                    [f.incidentId]: e.target.value,
                                  }))
                                }
                                placeholder="Outcome code"
                                aria-label={`Outcome code for ${f.reference}`}
                                className="min-w-[11rem] w-full rounded border border-line-strong bg-canvas px-3 py-2 font-mono text-base text-ink sm:w-40"
                              />
                              <button
                                type="button"
                                disabled={attemptMut.isPending}
                                onClick={() =>
                                  attemptMut.mutate({
                                    incidentId: f.incidentId,
                                    outcome: "no_answer",
                                    outcomeCode: fuOutcomeCodes[f.incidentId] ?? "",
                                  })
                                }
                                className="rounded border border-line-strong px-3 py-2 font-semibold hover:bg-canvas disabled:cursor-not-allowed disabled:opacity-40"
                              >
                                No answer
                              </button>
                              <button
                                type="button"
                                disabled={attemptMut.isPending}
                                onClick={() =>
                                  attemptMut.mutate({
                                    incidentId: f.incidentId,
                                    outcome: "reached",
                                    outcomeCode: fuOutcomeCodes[f.incidentId] ?? "",
                                  })
                                }
                                className="rounded border border-line-strong px-3 py-2 font-semibold hover:bg-canvas disabled:cursor-not-allowed disabled:opacity-40"
                              >
                                Reached
                              </button>
                              <button
                                type="button"
                                disabled={attemptMut.isPending}
                                onClick={() =>
                                  attemptMut.mutate({
                                    incidentId: f.incidentId,
                                    outcome: "declined",
                                    outcomeCode: fuOutcomeCodes[f.incidentId] ?? "",
                                  })
                                }
                                className="rounded border border-t-red/40 px-3 py-2 font-semibold text-t-red hover:bg-red-tint disabled:cursor-not-allowed disabled:opacity-40"
                              >
                                Declined
                              </button>
                              <button
                                type="button"
                                disabled={!allowedComplete || attemptMut.isPending}
                                onClick={() =>
                                  attemptMut.mutate({
                                    incidentId: f.incidentId,
                                    outcome: "completed",
                                    outcomeCode: fuOutcomeCodes[f.incidentId] ?? "",
                                  })
                                }
                                title={allowedComplete ? "Mark completed" : "Grant consent first"}
                                className="rounded bg-brand px-3 py-2 font-bold text-lime disabled:cursor-not-allowed disabled:opacity-40"
                              >
                                Complete
                              </button>
                            </div>
                          ) : null}
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          )}
        </section>
      ) : null}

      {canViewDSRs(role) || canViewBreaches(role) ? (
        <div className="grid min-w-0 gap-5 lg:grid-cols-2">
          {canViewDSRs(role) ? (
            <section className="console-card min-w-0 rounded-xl border border-line bg-panel">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <h2 className="flex items-center gap-2 text-lg font-bold text-ink">
                  <Clock className="h-4 w-4 text-t-pending" aria-hidden="true" />
                  Data-Subject Requests (14d)
                </h2>
                <span className="text-sm text-muted tabular-nums">
                  {data?.dsrs.length ?? 0} total
                </span>
              </div>

              {canManageDSR(role) ? (
                <form
                  className="mt-3 flex flex-col gap-3 rounded-lg border border-line bg-canvas p-3 sm:flex-row sm:flex-wrap sm:items-end"
                  onSubmit={(e) => {
                    e.preventDefault();
                    createDsrMut.mutate();
                  }}
                >
                  <label className="flex flex-col gap-1 text-sm font-semibold text-muted">
                    Type
                    <select
                      value={dsrType}
                      onChange={(e) => setDsrType(e.target.value as (typeof DSR_TYPES)[number])}
                      className="rounded-md border border-line-strong bg-panel px-3 py-2 text-base text-ink"
                    >
                      {DSR_TYPES.map((t) => (
                        <option key={t} value={t}>
                          {t}
                        </option>
                      ))}
                    </select>
                  </label>
                  <label className="flex flex-1 flex-col gap-1 text-sm font-semibold text-muted">
                    Opaque subject ref (no phone/name)
                    <input
                      type="text"
                      required
                      pattern="[a-zA-Z0-9][a-zA-Z0-9_.:-]{0,63}"
                      value={dsrSubject}
                      onChange={(e) => setDsrSubject(e.target.value)}
                      placeholder="SUBJ-2026-001"
                      className="w-full min-w-0 rounded-md border border-line-strong bg-panel px-3 py-2 font-mono text-base text-ink"
                    />
                  </label>
                  <label className="flex flex-col gap-1 text-sm font-semibold text-muted">
                    Incident UUID (optional)
                    <input
                      type="text"
                      value={dsrIncidentId}
                      onChange={(e) => setDsrIncidentId(e.target.value)}
                      placeholder="0193..."
                      className="w-full min-w-0 rounded-md border border-line-strong bg-panel px-3 py-2 font-mono text-base text-ink sm:w-48"
                    />
                  </label>
                  <button
                    type="submit"
                    disabled={createDsrMut.isPending}
                    className="rounded-md bg-brand px-3 py-2 text-base font-bold text-lime disabled:opacity-50"
                  >
                    Open DSR
                  </button>
                </form>
              ) : null}

              <div className="mt-4 space-y-2">
                {tasksQuery.isLoading ? (
                  <p className="py-4 text-center text-sm text-muted">Loading DSR entries…</p>
                ) : tasksQuery.isError ? (
                  <p className="py-4 text-center text-sm">
                    <span role="alert" className="font-semibold text-t-red">
                      Unable to load DSR entries.
                    </span>{" "}
                    <button
                      type="button"
                      onClick={() => void tasksQuery.refetch()}
                      className="ml-2 rounded border border-line-strong px-3 py-2 font-semibold text-ink hover:bg-canvas"
                    >
                      Retry
                    </button>
                  </p>
                ) : (data?.dsrs.length ?? 0) === 0 ? (
                  <p className="py-4 text-center text-sm text-muted">No DSR entries recorded.</p>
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
                        className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-line p-3 text-sm"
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
                          <div className="flex flex-wrap items-center gap-1.5">
                            <input
                              type="text"
                              value={dsrResolutions[d.id] ?? ""}
                              onChange={(e) =>
                                setDsrResolutions((prev) => ({ ...prev, [d.id]: e.target.value }))
                              }
                              placeholder="Resolution code"
                              aria-label={`Resolution code for ${d.subjectRef}`}
                              className="min-w-[11rem] w-full rounded border border-line-strong bg-canvas px-3 py-2 font-mono text-base text-ink sm:w-40"
                            />
                            <button
                              type="button"
                              disabled={advanceDsrMut.isPending}
                              onClick={() =>
                                advanceDsrMut.mutate({
                                  id: d.id,
                                  status: nextStatus,
                                  resolutionCode: dsrResolutions[d.id] ?? "",
                                })
                              }
                              className="rounded border border-line-strong px-3 py-2 font-semibold hover:bg-canvas disabled:cursor-not-allowed disabled:opacity-40"
                            >
                              Move to {nextStatus}
                            </button>
                            <button
                              type="button"
                              disabled={advanceDsrMut.isPending}
                              onClick={() =>
                                advanceDsrMut.mutate({
                                  id: d.id,
                                  status: "rejected",
                                  resolutionCode: dsrResolutions[d.id] ?? "",
                                })
                              }
                              className="rounded border border-t-red/40 px-3 py-2 font-semibold text-t-red hover:bg-red-tint disabled:cursor-not-allowed disabled:opacity-40"
                            >
                              Reject
                            </button>
                          </div>
                        ) : null}
                      </div>
                    );
                  })
                )}
              </div>
            </section>
          ) : null}

          {canViewBreaches(role) ? (
            <section className="console-card min-w-0 rounded-xl border border-line bg-panel">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <h2 className="flex items-center gap-2 text-lg font-bold text-ink">
                  <ShieldAlert className="h-4 w-4 text-t-red" aria-hidden="true" />
                  Breach register (R12)
                </h2>
                <span className="text-sm text-muted tabular-nums">
                  {data?.breaches.length ?? 0} total
                </span>
              </div>

              {canManageBreach(role) ? (
                <form
                  className="mt-3 flex flex-col gap-3 rounded-lg border border-line bg-canvas p-3 sm:flex-row sm:flex-wrap sm:items-end"
                  onSubmit={(e) => {
                    e.preventDefault();
                    breachMut.mutate();
                  }}
                >
                  <label className="flex flex-1 flex-col gap-1 text-sm font-semibold text-muted">
                    Coded summary (no PII)
                    <input
                      type="text"
                      required
                      pattern="[a-zA-Z0-9][a-zA-Z0-9_.:-]{0,63}"
                      value={breachCode}
                      onChange={(e) => setBreachCode(e.target.value)}
                      placeholder="BR-2026-001"
                      className="w-full min-w-0 rounded-md border border-line-strong bg-panel px-3 py-2 font-mono text-base text-ink"
                    />
                  </label>
                  <label className="flex flex-col gap-1 text-sm font-semibold text-muted">
                    Severity
                    <select
                      value={breachSev}
                      onChange={(e) =>
                        setBreachSev(e.target.value as (typeof BREACH_SEVERITIES)[number])
                      }
                      className="rounded-md border border-line-strong bg-panel px-3 py-2 text-base text-ink"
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
                    className="rounded-md bg-brand px-3 py-2 text-base font-bold text-lime disabled:opacity-50"
                  >
                    Log breach
                  </button>
                </form>
              ) : null}

              <div className="mt-4 space-y-2">
                {tasksQuery.isLoading ? (
                  <p className="py-4 text-center text-sm text-muted">Loading breach register…</p>
                ) : tasksQuery.isError ? (
                  <p className="py-4 text-center text-sm">
                    <span role="alert" className="font-semibold text-t-red">
                      Unable to load breach records.
                    </span>{" "}
                    <button
                      type="button"
                      onClick={() => void tasksQuery.refetch()}
                      className="ml-2 rounded border border-line-strong px-3 py-2 font-semibold text-ink hover:bg-canvas"
                    >
                      Retry
                    </button>
                  </p>
                ) : (data?.breaches.length ?? 0) === 0 ? (
                  <p className="py-4 text-center text-sm text-muted">No breach records logged.</p>
                ) : (
                  data?.breaches.map((b) => {
                    const next = BREACH_NEXT[b.status];
                    const dImm = formatCountdown(b.dueImmediate, nowMs);
                    const d24 = formatCountdown(b.due24h, nowMs);
                    const d48 = formatCountdown(b.due48h, nowMs);
                    const d72 = formatCountdown(b.due72h, nowMs);
                    const form7Val = breachForm7Refs[b.id] ?? b.pdpoForm7Ref;
                    const directiveVal = breachDirectives[b.id] ?? b.subjectNoticeDirective;
                    return (
                      <div
                        key={b.id}
                        className="space-y-1.5 rounded-lg border border-line p-3 text-sm"
                      >
                        <div className="flex flex-wrap items-center justify-between gap-2">
                          <span className="font-mono font-bold text-ink">
                            {b.summaryCode} · {b.severity.toUpperCase()}
                          </span>
                          <div className="flex flex-wrap items-center gap-1.5">
                            {b.pdpoForm7Ref ? (
                              <span className="rounded-full border border-line-strong bg-canvas px-2 py-0.5 font-mono text-sm text-ink">
                                Form 7: {b.pdpoForm7Ref}
                              </span>
                            ) : null}
                            {b.subjectNoticeDirective ? (
                              <span className="rounded-full bg-amber-tint px-2 py-0.5 text-sm font-semibold text-t-yellow">
                                {b.subjectNoticeDirective}
                              </span>
                            ) : null}
                            <span className="rounded-full bg-canvas px-2 py-0.5 font-semibold">
                              {b.status}
                            </span>
                          </div>
                        </div>
                        <div className="flex flex-wrap gap-3 text-muted tabular-nums">
                          <span
                            className={
                              dImm.overdue && b.status === "open"
                                ? "font-bold text-t-red"
                                : "font-semibold text-ink"
                            }
                          >
                            PDPO §23: Immediate (Form 7) · {dImm.label}
                          </span>
                          <span
                            className={
                              d24.overdue && b.status === "open" ? "text-t-red font-bold" : ""
                            }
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
                          <div className="mt-1.5 flex flex-wrap items-center gap-1.5">
                            <input
                              type="text"
                              value={form7Val}
                              onChange={(e) =>
                                setBreachForm7Refs((prev) => ({ ...prev, [b.id]: e.target.value }))
                              }
                              placeholder="PDPO Form 7 ref"
                              aria-label={`PDPO Form 7 ref for ${b.summaryCode}`}
                              className="min-w-[12rem] w-full rounded border border-line-strong bg-canvas px-3 py-2 font-mono text-base text-ink sm:w-44"
                            />
                            <select
                              value={directiveVal}
                              onChange={(e) =>
                                setBreachDirectives((prev) => ({ ...prev, [b.id]: e.target.value }))
                              }
                              aria-label={`Subject notice directive for ${b.summaryCode}`}
                              className="rounded border border-line-strong bg-canvas px-2 py-2 text-base text-ink"
                            >
                              {SUBJECT_NOTICE_DIRECTIVES.map((opt) => (
                                <option key={opt.value || "unset"} value={opt.value}>
                                  {opt.label}
                                </option>
                              ))}
                            </select>
                            <button
                              type="button"
                              disabled={stageMut.isPending}
                              onClick={() =>
                                stageMut.mutate({
                                  id: b.id,
                                  status: next,
                                  pdpoForm7Ref: form7Val,
                                  subjectNoticeDirective: directiveVal,
                                })
                              }
                              className="rounded border border-line-strong px-3 py-2 font-semibold hover:bg-canvas disabled:cursor-not-allowed disabled:opacity-40"
                            >
                              Advance to {next}
                            </button>
                            {b.status === "notified_authority" ? (
                              <button
                                type="button"
                                disabled={stageMut.isPending || !form7Val.trim()}
                                title={
                                  form7Val.trim()
                                    ? "Close breach with PDPO no-notice directive"
                                    : "Enter PDPO Form 7 reference first"
                                }
                                onClick={() =>
                                  stageMut.mutate({
                                    id: b.id,
                                    status: "closed",
                                    pdpoForm7Ref: form7Val,
                                    subjectNoticeDirective: "directed_no_notify",
                                  })
                                }
                                className="rounded bg-brand px-3 py-2 font-bold text-lime hover:bg-brand/90 disabled:cursor-not-allowed disabled:opacity-40"
                              >
                                Close (PDPO no subject notice)
                              </button>
                            ) : null}
                          </div>
                        ) : null}
                      </div>
                    );
                  })
                )}
              </div>
            </section>
          ) : null}
        </div>
      ) : null}

      {(data?.expiringResponders.length ?? 0) > 0 ? (
        <section className="console-card rounded-xl border border-line bg-panel">
          <h2 className="flex items-center gap-2 text-lg font-bold text-ink">
            <AlertCircle className="h-4 w-4 text-t-yellow" aria-hidden="true" />
            Expiring certifications / insurance (&lt; 30 days)
          </h2>
          <div className="mt-3 flex flex-wrap gap-2 text-sm tabular-nums">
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

      <IncidentDrawer
        incidentId={selectedIncidentId}
        role={role}
        onClose={() => setSelectedIncidentId(null)}
        onMutated={() => void invalidate()}
      />
    </div>
  );
}
