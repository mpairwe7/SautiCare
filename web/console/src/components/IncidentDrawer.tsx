import { useMutation, useQuery } from "@tanstack/react-query";
import { Check, Lock, Split, X } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { type ConsoleRole, canControlDispatch, canRevealPhone } from "../lib/auth";
import { consoleClient } from "../lib/client";
import { formatEAT, severityMeta } from "../lib/format";
import { RevealDialog } from "./RevealDialog";

interface IncidentDrawerProps {
  incidentId: string | null;
  role: ConsoleRole | undefined;
  onClose: () => void;
  onMutated: () => void;
}

function parseEscalationSummary(payloadJson: string): string {
  try {
    const parsed: unknown = JSON.parse(payloadJson);
    if (!parsed || typeof parsed !== "object") return "unspecified";
    const reason = Object.getOwnPropertyDescriptor(parsed, "reason")?.value;
    const role = Object.getOwnPropertyDescriptor(parsed, "role")?.value;
    const parts: string[] = [];
    if (typeof reason === "string" && reason) parts.push(reason);
    if (typeof role === "string" && role) parts.push(`role:${role}`);
    return parts.length > 0 ? parts.join(" · ") : "unspecified";
  } catch {
    return "unspecified";
  }
}

export function IncidentDrawer({ incidentId, role, onClose, onMutated }: IncidentDrawerProps) {
  const dialogRef = useRef<HTMLDialogElement | null>(null);
  const [revealOpen, setRevealOpen] = useState(false);
  const [memberId, setMemberId] = useState("");
  const [expectedMergeSeq, setExpectedMergeSeq] = useState("");
  const [actionMsg, setActionMsg] = useState<string | null>(null);

  useEffect(() => {
    const dlg = dialogRef.current;
    if (!dlg) return;
    if (incidentId) {
      setRevealOpen(false);
      setMemberId("");
      setExpectedMergeSeq("");
      setActionMsg(null);
      if (!dlg.open) dlg.showModal();
    } else if (dlg.open) {
      dlg.close();
    }
  }, [incidentId]);

  const query = useQuery({
    queryKey: ["incident", incidentId, role],
    queryFn: async () => {
      if (!incidentId) return null;
      const res = await consoleClient.getIncident({ incidentId });
      return res.detail ?? null;
    },
    enabled: Boolean(incidentId),
  });

  const ackMut = useMutation({
    mutationFn: async (seq: bigint) => {
      if (!incidentId) return;
      await consoleClient.acknowledgeEscalation({ incidentId, seq });
    },
    onSuccess: () => {
      setActionMsg("Escalation acknowledged.");
      void query.refetch();
      onMutated();
    },
    onError: (err) => {
      setActionMsg(err instanceof Error ? err.message : "Escalation acknowledgement failed.");
    },
  });

  const closeMut = useMutation({
    mutationFn: async () => {
      if (!incidentId) return;
      await consoleClient.closeIncident({ incidentId, reason: "coordinator_closed" });
    },
    onSuccess: () => {
      setActionMsg("Incident closed. Assigned responders are released.");
      void query.refetch();
      onMutated();
    },
    onError: (err) => {
      setActionMsg(err instanceof Error ? err.message : "Close rejected.");
    },
  });

  const splitMut = useMutation({
    mutationFn: async () => {
      if (!incidentId) return;
      const rawSeq = expectedMergeSeq.trim();
      if (rawSeq && !/^[1-9]\d*$/.test(rawSeq)) {
        throw new Error("Expected merge sequence must be a positive integer (>= 1).");
      }
      const parsedSeq = rawSeq ? BigInt(rawSeq) : 0n;
      await consoleClient.splitIncident({
        survivorId: incidentId,
        memberId: memberId.trim(),
        expectedMergeSeq: parsedSeq,
      });
    },
    onSuccess: () => {
      setMemberId("");
      setExpectedMergeSeq("");
      setActionMsg("Merged member split into standalone incident.");
      void query.refetch();
      onMutated();
    },
    onError: (err) => {
      const msg = err instanceof Error ? err.message : "Split rejected.";
      setActionMsg(`${msg} Confirm the member is still merged to this incident before retrying.`);
    },
  });

  const detail = query.data;
  const inc = detail?.incident;
  const meta = severityMeta(inc?.severity ?? "");

  let latestEscSeq = 0n;
  const escSummaries: string[] = [];
  for (const ev of detail?.events ?? []) {
    if (ev.type === "incident.escalated") {
      if (ev.seq > latestEscSeq) latestEscSeq = ev.seq;
      const summary = parseEscalationSummary(ev.payloadJson);
      if (!escSummaries.includes(summary)) escSummaries.push(summary);
    }
  }

  return (
    <dialog
      ref={dialogRef}
      aria-label="Incident details"
      onCancel={(e) => {
        if (e.target !== e.currentTarget) return;
        e.preventDefault();
        onClose();
      }}
      className="ml-auto mr-0 my-0 h-dvh max-h-none w-full max-w-xl border-0 border-l border-line-strong bg-panel p-0 text-ink shadow-2xl backdrop:bg-brand/30"
    >
      {incidentId ? (
        <div className="flex h-full min-w-0 flex-col">
          <div className="console-card flex items-start justify-between gap-3 border-b border-line">
            <div className="min-w-0">
              <div className="flex flex-wrap items-center gap-2">
                <span className="font-mono text-base font-bold text-ink tabular-nums">
                  {inc?.reference ?? "Loading…"}
                </span>
                {inc ? (
                  <span
                    className={`rounded-full border px-2 py-1 text-sm font-bold ${meta.className}`}
                  >
                    {meta.label}
                  </span>
                ) : null}
              </div>
              <p className="mt-1 text-base text-muted">
                {inc
                  ? `${inc.state} · ${inc.channel} · v${inc.version.toString()}`
                  : "Fetching incident trail"}
              </p>
            </div>
            <button
              type="button"
              onClick={onClose}
              aria-label="Close incident details"
              className="console-icon-btn rounded-md text-muted hover:bg-canvas hover:text-ink"
            >
              <X className="h-5 w-5" aria-hidden="true" />
            </button>
          </div>

          <div className="console-card flex-1 space-y-5 overflow-y-auto">
            {query.isLoading ? (
              <p className="text-base text-muted">Loading incident detail…</p>
            ) : query.isError ? (
              <p role="alert" className="text-base text-t-red">
                Unable to load incident details.
              </p>
            ) : inc ? (
              <>
                <div className="flex flex-wrap gap-2">
                  {canRevealPhone(role) ? (
                    <button
                      type="button"
                      onClick={() => setRevealOpen(true)}
                      className="inline-flex items-center gap-2 rounded-lg border border-t-red/40 bg-red-tint px-3 py-2 text-base font-bold text-t-red hover:border-t-red"
                    >
                      <Lock className="h-3.5 w-3.5" aria-hidden="true" />
                      Reveal caller phone
                    </button>
                  ) : null}
                  {canControlDispatch(role) &&
                  inc &&
                  inc.state !== "closed" &&
                  inc.state !== "merged" ? (
                    <button
                      type="button"
                      onClick={() => closeMut.mutate()}
                      disabled={closeMut.isPending}
                      className="inline-flex items-center gap-2 rounded-lg border border-line-strong bg-panel px-3 py-2 text-base font-bold text-ink hover:bg-lime-tint disabled:opacity-50"
                    >
                      Close incident
                    </button>
                  ) : null}
                  {canControlDispatch(role) && latestEscSeq > 0n ? (
                    <button
                      type="button"
                      onClick={() => ackMut.mutate(latestEscSeq)}
                      disabled={ackMut.isPending}
                      className="inline-flex items-center gap-2 rounded-lg bg-brand px-3 py-2 text-base font-bold text-lime disabled:opacity-50"
                    >
                      <Check className="h-3.5 w-3.5" aria-hidden="true" />
                      Acknowledge through #{latestEscSeq.toString()}
                    </button>
                  ) : null}
                </div>

                {escSummaries.length > 0 ? (
                  <p className="rounded-lg border border-t-yellow/30 bg-amber-tint px-3 py-2 text-base text-t-yellow">
                    <strong className="font-bold">Recorded escalation reasons:</strong>{" "}
                    {escSummaries.join(", ")}
                  </p>
                ) : null}

                {actionMsg ? (
                  <p
                    role="status"
                    className="rounded-lg border border-line bg-canvas px-3 py-2 text-base text-ink"
                  >
                    {actionMsg}
                  </p>
                ) : null}

                <dl className="grid grid-cols-1 gap-3 rounded-lg border border-line bg-canvas/60 p-3 text-base min-[24.375rem]:grid-cols-2">
                  <div>
                    <dt className="text-muted">Category</dt>
                    <dd className="font-semibold text-ink">{inc.category || "—"}</dd>
                  </div>
                  <div>
                    <dt className="text-muted">Age band</dt>
                    <dd className="font-semibold text-ink">{inc.ageBand || "—"}</dd>
                  </div>
                  <div>
                    <dt className="text-muted">Ward</dt>
                    <dd className="font-semibold text-ink">{inc.ward || "—"}</dd>
                  </div>
                  <div>
                    <dt className="text-muted">Landmark</dt>
                    <dd className="font-semibold text-ink">{inc.landmark || "—"}</dd>
                  </div>
                  <div>
                    <dt className="text-muted">Location quality</dt>
                    <dd className="font-semibold text-ink">{inc.locationQuality || "—"}</dd>
                  </div>
                  <div>
                    <dt className="text-muted">Absorbed duplicates</dt>
                    <dd className="font-semibold text-ink tabular-nums">{inc.absorbedCount}</dd>
                  </div>
                </dl>

                <section>
                  <h3 className="mb-2 text-sm font-bold uppercase text-muted">
                    Timestamps (T1–T7, EAT)
                  </h3>
                  <div className="grid grid-cols-1 gap-2 text-base tabular-nums min-[24.375rem]:grid-cols-2">
                    {[
                      { label: "T1 Opened", ts: inc.t1 },
                      { label: "T2 Dispatched", ts: inc.t2 },
                      { label: "T3 First alert", ts: inc.t3 },
                      { label: "T4 Accepted", ts: inc.t4 },
                      { label: "T5 On scene", ts: inc.t5 },
                      { label: "T6 Departed", ts: inc.t6 },
                      { label: "T7 At facility", ts: inc.t7 },
                    ].map((item) => (
                      <div key={item.label} className="rounded border border-line px-3 py-2">
                        <span className="block text-sm font-semibold text-muted">{item.label}</span>
                        <span className="font-semibold text-ink">{formatEAT(item.ts)}</span>
                      </div>
                    ))}
                  </div>
                </section>

                {detail.alerts.length > 0 ? (
                  <section>
                    <h3 className="mb-2 text-sm font-bold uppercase text-muted">
                      Responder alerts ({detail.alerts.length})
                    </h3>
                    <div className="overflow-x-auto rounded-lg border border-line">
                      <table className="w-full min-w-[20rem] text-left text-base">
                        <thead className="bg-canvas text-muted">
                          <tr>
                            <th className="px-3 py-2 font-semibold">Role</th>
                            <th className="px-3 py-2 font-semibold">Ring/Wave</th>
                            <th className="px-3 py-2 font-semibold">Outcome</th>
                            <th className="px-3 py-2 font-semibold">Reason</th>
                          </tr>
                        </thead>
                        <tbody className="divide-y divide-line tabular-nums">
                          {detail.alerts.map((a) => (
                            <tr key={a.id}>
                              <td className="px-3 py-2 font-medium">{a.role}</td>
                              <td className="px-3 py-2">
                                {a.ring}/{a.wave}
                              </td>
                              <td className="px-3 py-2">{a.outcome}</td>
                              <td className="px-3 py-2 text-muted">{a.declineReason || "—"}</td>
                            </tr>
                          ))}
                        </tbody>
                      </table>
                    </div>
                  </section>
                ) : null}

                {detail.assignments.length > 0 ? (
                  <section>
                    <h3 className="mb-2 text-sm font-bold uppercase text-muted">
                      Assignments ({detail.assignments.length})
                    </h3>
                    <div className="space-y-2 text-base tabular-nums">
                      {detail.assignments.map((as) => (
                        <div
                          key={`${as.role}-${as.responderId}`}
                          className="flex flex-wrap items-center justify-between gap-2 rounded border border-line px-3 py-2"
                        >
                          <span className="font-semibold text-ink uppercase">
                            {as.role} ·{" "}
                            <span className="font-mono">{as.responderId.slice(0, 8)}</span>
                          </span>
                          <span className="text-muted">
                            Accepted {formatEAT(as.acceptedAt)}
                            {as.releasedAt ? ` · Released ${formatEAT(as.releasedAt)}` : ""}
                          </span>
                        </div>
                      ))}
                    </div>
                  </section>
                ) : null}

                {detail.forwards.length > 0 ? (
                  <section>
                    <h3 className="mb-2 text-sm font-bold uppercase text-muted">
                      Facility forwards ({detail.forwards.length})
                    </h3>
                    <div className="space-y-2 text-base tabular-nums">
                      {detail.forwards.map((fw) => (
                        <div
                          key={`${fw.facilityId}-${fw.gazetteerVersion}`}
                          className="flex flex-wrap items-center justify-between gap-2 rounded border border-line px-3 py-2"
                        >
                          <span className="font-mono font-semibold text-ink">{fw.facilityId}</span>
                          <span className="text-muted">
                            {fw.acknowledgedAt
                              ? `Acked ${formatEAT(fw.acknowledgedAt)}`
                              : fw.timedOutAt
                                ? `Timed out ${formatEAT(fw.timedOutAt)}`
                                : `Sent ${formatEAT(fw.sentAt)}`}
                          </span>
                        </div>
                      ))}
                    </div>
                  </section>
                ) : null}

                {canControlDispatch(role) && inc.absorbedCount > 0 ? (
                  <section className="rounded-lg border border-line bg-canvas p-3">
                    <h3 className="text-base font-bold text-ink">Split wrongly merged call</h3>
                    <div className="mt-2 flex flex-wrap gap-2">
                      <input
                        type="text"
                        value={memberId}
                        onChange={(e) => setMemberId(e.target.value)}
                        placeholder="Member incident UUID"
                        aria-label="Member incident UUID"
                        className="min-w-0 w-full flex-1 rounded-md border border-line-strong bg-panel px-3 py-2 text-base font-mono sm:min-w-[11rem]"
                      />
                      <input
                        type="number"
                        min={1}
                        value={expectedMergeSeq}
                        onChange={(e) => setExpectedMergeSeq(e.target.value)}
                        placeholder="Merge seq (opt)"
                        aria-label="Expected merge sequence (optional)"
                        className="w-full rounded-md border border-line-strong bg-panel px-3 py-2 text-base font-mono tabular-nums sm:w-36"
                      />
                      <button
                        type="button"
                        disabled={!memberId.trim() || splitMut.isPending}
                        onClick={() => splitMut.mutate()}
                        className="inline-flex items-center gap-2 rounded-md border border-line-strong bg-panel px-3 py-2 text-base font-semibold hover:bg-lime-tint disabled:opacity-50"
                      >
                        <Split className="h-3.5 w-3.5" aria-hidden="true" />
                        Split
                      </button>
                    </div>
                  </section>
                ) : null}

                <section>
                  <h3 className="mb-2 text-sm font-bold uppercase text-muted">
                    Append-only event timeline ({detail.events.length})
                  </h3>
                  <ol className="space-y-2 text-base">
                    {detail.events.map((ev) => (
                      <li
                        key={ev.seq.toString()}
                        className="rounded-md border border-line px-3 py-2"
                      >
                        <div className="flex flex-wrap items-center justify-between gap-2 tabular-nums">
                          <span className="font-mono font-bold text-ink">
                            #{ev.seq.toString()} {ev.type}
                          </span>
                          <span className="text-muted">{formatEAT(ev.recordedAt)}</span>
                        </div>
                        <div className="mt-1 text-sm font-medium text-muted">
                          Actor: {ev.actorKind} {ev.logicVersion ? `· ${ev.logicVersion}` : ""}
                          {ev.type === "incident.escalated"
                            ? ` · ${parseEscalationSummary(ev.payloadJson)}`
                            : ""}
                        </div>
                      </li>
                    ))}
                  </ol>
                </section>
              </>
            ) : null}
          </div>
        </div>
      ) : null}

      {incidentId && inc ? (
        <RevealDialog
          key={inc.id}
          open={revealOpen}
          incidentId={inc.id}
          reference={inc.reference}
          onClose={() => setRevealOpen(false)}
        />
      ) : null}
    </dialog>
  );
}
