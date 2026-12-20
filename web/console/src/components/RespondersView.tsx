import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { useMutation, useQuery } from "@tanstack/react-query";
import { ChevronDown, ChevronRight, Pencil, X } from "lucide-react";
import { Fragment, useEffect, useRef, useState } from "react";
import type { ResponderSummary } from "../gen/sauti/v1/console_pb";
import { type ConsoleRole, canControlDispatch } from "../lib/auth";
import { consoleClient } from "../lib/client";
import { formatEAT, formatEATDate, tsToDate } from "../lib/format";

interface RespondersViewProps {
  role: ConsoleRole | undefined;
}

const RESPONDER_STATUSES = ["active", "suspended", "retired"] as const;
const CADRE_OPTIONS = ["", "vht", "transporter", "urcs", "chew", "emt"] as const;

function toDateInput(d: Date | null): string {
  if (!d) return "";
  return d.toISOString().slice(0, 10);
}

export function RespondersView({ role }: RespondersViewProps) {
  const [roleFilter, setRoleFilter] = useState<"all" | "vht" | "transporter">("all");
  const [expandedId, setExpandedId] = useState<string | null>(null);
  const [editing, setEditing] = useState<ResponderSummary | null>(null);
  const [certAt, setCertAt] = useState("");
  const [insUntil, setInsUntil] = useState("");
  const [kitOk, setKitOk] = useState(true);
  const [resStatus, setResStatus] = useState<(typeof RESPONDER_STATUSES)[number]>("active");
  const [certUntil, setCertUntil] = useState("");
  const [skillsCSV, setSkillsCSV] = useState("");
  const [scope, setScope] = useState("");
  const [cadre, setCadre] = useState("");
  const [availErr, setAvailErr] = useState<string | null>(null);
  const [editNotice, setEditNotice] = useState<string | null>(null);
  const dialogRef = useRef<HTMLDialogElement | null>(null);

  useEffect(() => {
    const dlg = dialogRef.current;
    if (!dlg) return;
    if (editing) {
      setCertAt(toDateInput(tsToDate(editing.certifiedAt)));
      setInsUntil(toDateInput(tsToDate(editing.insuredUntil)));
      setKitOk(editing.kitOk);
      setResStatus(
        RESPONDER_STATUSES.includes(editing.status as (typeof RESPONDER_STATUSES)[number])
          ? (editing.status as (typeof RESPONDER_STATUSES)[number])
          : "active",
      );
      setCertUntil(toDateInput(tsToDate(editing.certifiedUntil)));
      setSkillsCSV(editing.skills.join(", "));
      setScope(editing.scopeOfPractice);
      setCadre(editing.cadreAffiliation);
      setEditNotice(null);
      if (!dlg.open) dlg.showModal();
    } else if (dlg.open) {
      dlg.close();
    }
  }, [editing]);

  const listQuery = useQuery({
    queryKey: ["responders"],
    queryFn: async () => consoleClient.listResponders({}),
  });

  const histQuery = useQuery({
    queryKey: ["responder-history", expandedId],
    queryFn: async () => {
      if (!expandedId) return [];
      const res = await consoleClient.getResponderHistory({
        responderId: expandedId,
        limit: 25,
      });
      return res.items;
    },
    enabled: Boolean(expandedId),
  });

  const availMut = useMutation({
    mutationFn: async (vars: { id: string; available: boolean }) => {
      await consoleClient.setResponderAvailability({
        responderId: vars.id,
        available: vars.available,
      });
    },
    onSuccess: async () => {
      setAvailErr(null);
      await listQuery.refetch();
    },
    onError: (err) => {
      setAvailErr(err instanceof Error ? err.message : "Unable to update responder shift.");
    },
  });

  const gatesMut = useMutation({
    mutationFn: async () => {
      if (!editing) return;
      const origCertAt = toDateInput(tsToDate(editing.certifiedAt));
      const origInsUntil = toDateInput(tsToDate(editing.insuredUntil));
      const nextCertAt =
        certAt === origCertAt
          ? editing.certifiedAt
          : certAt
            ? timestampFromDate(new Date(`${certAt}T00:00:00Z`))
            : undefined;
      const nextInsUntil =
        insUntil === origInsUntil
          ? editing.insuredUntil
          : insUntil
            ? timestampFromDate(new Date(`${insUntil}T23:59:59Z`))
            : undefined;
      await consoleClient.setResponderGates({
        responderId: editing.id,
        ...(nextCertAt ? { certifiedAt: nextCertAt } : {}),
        ...(nextInsUntil ? { insuredUntil: nextInsUntil } : {}),
        kitOk,
        status: resStatus,
      });
    },
    onSuccess: async () => {
      setEditNotice("Responder gates saved and audited.");
      await listQuery.refetch();
    },
    onError: (err) => setEditNotice(err instanceof Error ? err.message : "Gates update rejected."),
  });

  const qualsMut = useMutation({
    mutationFn: async () => {
      if (!editing) return;
      const skills = skillsCSV
        .split(",")
        .map((s) => s.trim())
        .filter(Boolean);
      const origCertUntil = toDateInput(tsToDate(editing.certifiedUntil));
      const nextCertUntil =
        certUntil === origCertUntil
          ? editing.certifiedUntil
          : certUntil
            ? timestampFromDate(new Date(`${certUntil}T23:59:59Z`))
            : undefined;
      await consoleClient.setResponderQualifications({
        responderId: editing.id,
        ...(nextCertUntil ? { certifiedUntil: nextCertUntil } : {}),
        skills,
        scopeOfPractice: scope.trim(),
        cadreAffiliation: cadre.trim(),
      });
    },
    onSuccess: async () => {
      setEditNotice("Responder qualifications saved and audited.");
      await listQuery.refetch();
    },
    onError: (err) =>
      setEditNotice(err instanceof Error ? err.message : "Qualifications update rejected."),
  });

  const rows = (listQuery.data?.responders ?? []).filter(
    (r) => roleFilter === "all" || r.role === roleFilter,
  );

  return (
    <section className="rounded-xl border border-line bg-panel">
      <div className="flex flex-wrap items-center justify-between gap-3 border-b border-line px-5 py-4">
        <div>
          <h2 className="text-base font-bold text-ink">Responder registry</h2>
          <p className="text-xs text-muted">
            No personal names or phones displayed. Qualification fields match MoH SP II (ADR-0047).
          </p>
        </div>
        <fieldset className="flex gap-1.5 border-0 p-0" aria-label="Filter responders by role">
          {(["all", "vht", "transporter"] as const).map((r) => (
            <button
              key={r}
              type="button"
              onClick={() => setRoleFilter(r)}
              aria-pressed={roleFilter === r}
              className={`rounded-full border px-3 py-1 text-xs font-bold uppercase ${
                roleFilter === r
                  ? "border-brand bg-brand text-lime"
                  : "border-line bg-canvas text-muted hover:text-ink"
              }`}
            >
              {r}
            </button>
          ))}
        </fieldset>
      </div>

      {availErr ? (
        <p
          role="alert"
          className="border-b border-line bg-red-tint px-5 py-2 text-xs font-semibold text-t-red"
        >
          {availErr}
        </p>
      ) : null}
      <div className="overflow-x-auto">
        <table className="w-full min-w-[820px] text-left text-xs">
          <thead className="border-b border-line bg-canvas/70 uppercase tracking-wide text-muted">
            <tr>
              <th className="px-4 py-2.5 font-semibold">Responder</th>
              <th className="px-3 py-2.5 font-semibold">Ward / Stage</th>
              <th className="px-3 py-2.5 font-semibold">Skills / Cadre</th>
              <th className="px-3 py-2.5 font-semibold">Refresher / Insurance</th>
              <th className="px-3 py-2.5 font-semibold">Eligibility</th>
              <th className="px-3 py-2.5 font-semibold">Shift &amp; Gates</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-line tabular-nums">
            {listQuery.isLoading ? (
              <tr>
                <td colSpan={6} className="px-4 py-10 text-center text-sm text-muted">
                  Loading responders…
                </td>
              </tr>
            ) : listQuery.isError ? (
              <tr>
                <td colSpan={6} className="px-4 py-10 text-center text-sm">
                  <span role="alert" className="font-semibold text-t-red">
                    Unable to load responder registry.
                  </span>{" "}
                  <button
                    type="button"
                    onClick={() => void listQuery.refetch()}
                    className="ml-2 rounded border border-line-strong px-2.5 py-1 text-xs font-semibold text-ink hover:bg-canvas"
                  >
                    Retry
                  </button>
                </td>
              </tr>
            ) : rows.length === 0 ? (
              <tr>
                <td colSpan={6} className="px-4 py-10 text-center text-sm text-muted">
                  No responders registered for this filter.
                </td>
              </tr>
            ) : (
              rows.map((r) => {
                const expanded = expandedId === r.id;
                return (
                  <Fragment key={r.id}>
                    <tr className="hover:bg-lime-tint/30">
                      <td className="px-4 py-3">
                        <button
                          type="button"
                          onClick={() => setExpandedId(expanded ? null : r.id)}
                          aria-expanded={expanded}
                          className="inline-flex items-center gap-1.5 font-semibold text-ink hover:underline"
                        >
                          {expanded ? (
                            <ChevronDown className="h-3.5 w-3.5" aria-hidden="true" />
                          ) : (
                            <ChevronRight className="h-3.5 w-3.5" aria-hidden="true" />
                          )}
                          <span className="uppercase">{r.role}</span>
                          <span className="font-mono text-muted">{r.id.slice(0, 8)}</span>
                        </button>
                      </td>
                      <td className="px-3 py-3">
                        <span className="font-semibold text-ink">{r.ward}</span>
                        <span className="block text-muted">{r.stage}</span>
                      </td>
                      <td className="px-3 py-3">
                        <div>{r.skills.length > 0 ? r.skills.join(", ") : "—"}</div>
                        <div className="text-muted">
                          {r.scopeOfPractice || "scope unset"} ·{" "}
                          {r.cadreAffiliation || "cadre unset"}
                        </div>
                      </td>
                      <td className="px-3 py-3">
                        <div>Cert: {formatEATDate(r.certifiedUntil)}</div>
                        <div className="text-muted">Ins: {formatEATDate(r.insuredUntil)}</div>
                      </td>
                      <td className="px-3 py-3">
                        {r.eligibleNow ? (
                          <span className="rounded-full bg-green-tint px-2 py-0.5 font-bold text-t-green">
                            Eligible
                          </span>
                        ) : (
                          <span className="rounded-full bg-canvas px-2 py-0.5 font-semibold text-muted">
                            {r.gateFailureReason || "ineligible"}
                          </span>
                        )}
                      </td>
                      <td className="px-3 py-3">
                        {canControlDispatch(role) ? (
                          <div className="flex flex-wrap gap-1.5">
                            <button
                              type="button"
                              disabled={availMut.isPending}
                              onClick={() =>
                                availMut.mutate({ id: r.id, available: !r.onShiftNow })
                              }
                              className="rounded-md border border-line-strong bg-panel px-2.5 py-1 font-semibold hover:bg-canvas disabled:opacity-50"
                            >
                              {r.onShiftNow ? "Set off-shift" : "Set on-shift"}
                            </button>
                            <button
                              type="button"
                              onClick={() => setEditing(r)}
                              className="inline-flex items-center gap-1 rounded-md border border-line-strong bg-canvas px-2 py-1 font-semibold text-ink hover:bg-lime-tint"
                            >
                              <Pencil className="h-3 w-3" aria-hidden="true" />
                              Edit
                            </button>
                          </div>
                        ) : (
                          <span className="text-muted">
                            {r.onShiftNow ? "On shift" : "Off shift"}
                          </span>
                        )}
                      </td>
                    </tr>
                    {expanded ? (
                      <tr className="bg-canvas/50">
                        <td colSpan={6} className="px-6 py-3">
                          <div className="text-xs font-bold text-ink">Recent alert history</div>
                          {histQuery.isLoading ? (
                            <p className="mt-1 text-xs text-muted">Loading history…</p>
                          ) : histQuery.isError ? (
                            <p className="mt-1 text-xs">
                              <span role="alert" className="font-semibold text-t-red">
                                Unable to load alert history.
                              </span>{" "}
                              <button
                                type="button"
                                onClick={() => void histQuery.refetch()}
                                className="ml-2 rounded border border-line-strong px-2 py-0.5 font-semibold text-ink hover:bg-canvas"
                              >
                                Retry
                              </button>
                            </p>
                          ) : (histQuery.data?.length ?? 0) === 0 ? (
                            <p className="mt-1 text-xs text-muted">No alerts recorded yet.</p>
                          ) : (
                            <ul className="mt-2 space-y-1">
                              {histQuery.data?.map((h) => (
                                <li
                                  key={h.alertId}
                                  className="flex flex-wrap gap-3 text-xs text-muted"
                                >
                                  <span className="font-semibold text-ink">{h.outcome}</span>
                                  <span>{h.declineReason || "—"}</span>
                                  <span>{formatEAT(h.sentAt)}</span>
                                </li>
                              ))}
                            </ul>
                          )}
                        </td>
                      </tr>
                    ) : null}
                  </Fragment>
                );
              })
            )}
          </tbody>
        </table>
      </div>

      <dialog
        ref={dialogRef}
        aria-label="Edit responder gates and qualifications"
        onCancel={(e) => {
          if (e.target !== e.currentTarget) return;
          e.preventDefault();
          setEditing(null);
        }}
        className="m-auto w-full max-w-lg rounded-xl border border-line-strong bg-panel p-0 text-ink shadow-xl"
      >
        {editing ? (
          <div>
            <div className="flex items-start justify-between border-b border-line px-5 py-4">
              <div>
                <h3 className="text-base font-bold text-ink">
                  Update responder {editing.role.toUpperCase()} {editing.id.slice(0, 8)}
                </h3>
                <p className="text-xs text-muted">
                  All changes write a verifiable staff-attributed audit entry.
                </p>
              </div>
              <button
                type="button"
                onClick={() => setEditing(null)}
                aria-label="Close responder editor"
                className="rounded-md p-1 text-muted hover:bg-canvas hover:text-ink"
              >
                <X className="h-4 w-4" aria-hidden="true" />
              </button>
            </div>

            <div className="space-y-4 px-5 py-4 text-xs">
              {editNotice ? (
                <p
                  role="status"
                  className="rounded-lg border border-line bg-canvas px-3 py-2 font-semibold text-ink"
                >
                  {editNotice}
                </p>
              ) : null}

              <form
                className="space-y-3 rounded-lg border border-line bg-canvas/60 p-3.5"
                onSubmit={(e) => {
                  e.preventDefault();
                  gatesMut.mutate();
                }}
              >
                <div className="font-bold text-ink">Eligibility gates</div>
                <div className="grid grid-cols-2 gap-2.5">
                  <label className="flex flex-col gap-1 text-muted">
                    Certified date
                    <input
                      type="date"
                      value={certAt}
                      onChange={(e) => setCertAt(e.target.value)}
                      className="rounded border border-line-strong bg-panel px-2 py-1 text-ink"
                    />
                  </label>
                  <label className="flex flex-col gap-1 text-muted">
                    Insured until
                    <input
                      type="date"
                      value={insUntil}
                      onChange={(e) => setInsUntil(e.target.value)}
                      className="rounded border border-line-strong bg-panel px-2 py-1 text-ink"
                    />
                  </label>
                  <label className="flex flex-col gap-1 text-muted">
                    Status
                    <select
                      value={resStatus}
                      onChange={(e) =>
                        setResStatus(e.target.value as (typeof RESPONDER_STATUSES)[number])
                      }
                      className="rounded border border-line-strong bg-panel px-2 py-1 text-ink"
                    >
                      {RESPONDER_STATUSES.map((s) => (
                        <option key={s} value={s}>
                          {s}
                        </option>
                      ))}
                    </select>
                  </label>
                  <label className="inline-flex items-center gap-2 self-end pb-1 font-semibold text-ink">
                    <input
                      type="checkbox"
                      checked={kitOk}
                      onChange={(e) => setKitOk(e.target.checked)}
                    />
                    Kit verified OK
                  </label>
                </div>
                <button
                  type="submit"
                  disabled={gatesMut.isPending}
                  className="rounded-md bg-brand px-3 py-1.5 font-bold text-lime disabled:opacity-50"
                >
                  Save gates
                </button>
              </form>

              <form
                className="space-y-3 rounded-lg border border-line bg-canvas/60 p-3.5"
                onSubmit={(e) => {
                  e.preventDefault();
                  qualsMut.mutate();
                }}
              >
                <div className="font-bold text-ink">MoH SP II qualifications (ADR-0047)</div>
                <div className="grid grid-cols-2 gap-2.5">
                  <label className="flex flex-col gap-1 text-muted">
                    Refresher certified until
                    <input
                      type="date"
                      value={certUntil}
                      onChange={(e) => setCertUntil(e.target.value)}
                      className="rounded border border-line-strong bg-panel px-2 py-1 text-ink"
                    />
                  </label>
                  <label className="flex flex-col gap-1 text-muted">
                    Cadre affiliation
                    <select
                      value={cadre}
                      onChange={(e) => setCadre(e.target.value)}
                      className="rounded border border-line-strong bg-panel px-2 py-1 text-ink"
                    >
                      {CADRE_OPTIONS.map((c) => (
                        <option key={c || "none"} value={c}>
                          {c || "unset"}
                        </option>
                      ))}
                    </select>
                  </label>
                  <label className="col-span-2 flex flex-col gap-1 text-muted">
                    Skills (comma-separated codes)
                    <input
                      type="text"
                      value={skillsCSV}
                      onChange={(e) => setSkillsCSV(e.target.value)}
                      placeholder="first_aid, basic_obstetric"
                      className="rounded border border-line-strong bg-panel px-2 py-1 font-mono text-ink"
                    />
                  </label>
                  <label className="col-span-2 flex flex-col gap-1 text-muted">
                    Scope of practice code
                    <input
                      type="text"
                      value={scope}
                      onChange={(e) => setScope(e.target.value)}
                      placeholder="basic_first_aid"
                      className="rounded border border-line-strong bg-panel px-2 py-1 font-mono text-ink"
                    />
                  </label>
                </div>
                <button
                  type="submit"
                  disabled={qualsMut.isPending}
                  className="rounded-md bg-brand px-3 py-1.5 font-bold text-lime disabled:opacity-50"
                >
                  Save qualifications
                </button>
              </form>
            </div>
          </div>
        ) : null}
      </dialog>
    </section>
  );
}
