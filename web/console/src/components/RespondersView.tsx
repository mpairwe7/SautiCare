import { useMutation, useQuery } from "@tanstack/react-query";
import { ChevronDown, ChevronRight } from "lucide-react";
import { Fragment, useState } from "react";
import { type ConsoleRole, canControlDispatch } from "../lib/auth";
import { consoleClient } from "../lib/client";
import { formatEAT, formatEATDate } from "../lib/format";

interface RespondersViewProps {
  role: ConsoleRole | undefined;
}

export function RespondersView({ role }: RespondersViewProps) {
  const [roleFilter, setRoleFilter] = useState<"all" | "vht" | "transporter">("all");
  const [expandedId, setExpandedId] = useState<string | null>(null);
  const [availErr, setAvailErr] = useState<string | null>(null);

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
    onSuccess: () => {
      setAvailErr(null);
      void listQuery.refetch();
    },
    onError: (err) => {
      setAvailErr(err instanceof Error ? err.message : "Unable to update responder shift.");
    },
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
              <th className="px-3 py-2.5 font-semibold">Shift</th>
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
                          <button
                            type="button"
                            disabled={availMut.isPending}
                            onClick={() => availMut.mutate({ id: r.id, available: !r.onShiftNow })}
                            className="rounded-md border border-line-strong bg-panel px-2.5 py-1 font-semibold hover:bg-canvas disabled:opacity-50"
                          >
                            {r.onShiftNow ? "Set off-shift" : "Set on-shift"}
                          </button>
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
    </section>
  );
}
