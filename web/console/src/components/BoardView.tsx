import { useMutation, useQuery } from "@tanstack/react-query";
import { AlertTriangle, Check, RefreshCw } from "lucide-react";
import { useEffect, useMemo, useState } from "react";
import type { BoardSnapshot } from "../gen/sauti/v1/console_pb";
import { type ConsoleRole, canControlDispatch } from "../lib/auth";
import { consoleClient } from "../lib/client";
import { formatElapsed, severityMeta } from "../lib/format";
import { FacilityMap } from "./FacilityMap";
import { IncidentDrawer } from "./IncidentDrawer";

interface BoardViewProps {
  snapshot: BoardSnapshot | null;
  role: ConsoleRole | undefined;
  includeTerminal: boolean;
  onToggleTerminal: (next: boolean) => void;
  onRefresh: () => Promise<void>;
}

const SEVERITY_FILTERS = ["all", "red", "yellow", "green"] as const;
const SORT_OPTIONS = [
  { value: "priority", label: "Severity & T2" },
  { value: "oldest", label: "Longest elapsed" },
  { value: "newest", label: "Newest first" },
] as const;

export function BoardView({
  snapshot,
  role,
  includeTerminal,
  onToggleTerminal,
  onRefresh,
}: BoardViewProps) {
  const [sevFilter, setSevFilter] = useState<(typeof SEVERITY_FILTERS)[number]>("all");
  const [searchQuery, setSearchQuery] = useState("");
  const [categoryFilter, setCategoryFilter] = useState("all");
  const [escalatedOnly, setEscalatedOnly] = useState(false);
  const [sortBy, setSortBy] = useState<(typeof SORT_OPTIONS)[number]["value"]>("priority");
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [ackErr, setAckErr] = useState<string | null>(null);
  const [nowMs, setNowMs] = useState(() => Date.now());

  useEffect(() => {
    const id = setInterval(() => setNowMs(Date.now()), 1000);
    return () => clearInterval(id);
  }, []);

  const gazQuery = useQuery({
    queryKey: ["gazetteer"],
    queryFn: async () => consoleClient.getGazetteer({}),
    staleTime: 60_000,
  });

  const ackMut = useMutation({
    mutationFn: async ({ incidentId, seq }: { incidentId: string; seq: bigint }) => {
      await consoleClient.acknowledgeEscalation({ incidentId, seq });
    },
    onSuccess: () => {
      setAckErr(null);
      void onRefresh();
    },
    onError: (err) => {
      setAckErr(err instanceof Error ? err.message : "Failed to acknowledge escalation.");
    },
  });

  const incidents = snapshot?.incidents ?? [];
  const activeIncidents = useMemo(
    () => incidents.filter((i) => i.state !== "closed" && i.state !== "merged"),
    [incidents],
  );
  const categories = useMemo(() => {
    const set = new Set<string>();
    for (const i of incidents) {
      if (i.category) set.add(i.category);
    }
    return Array.from(set).sort();
  }, [incidents]);
  const filtersActive =
    sevFilter !== "all" || categoryFilter !== "all" || escalatedOnly || searchQuery.trim() !== "";
  const filtered = useMemo(() => {
    const q = searchQuery.trim().toLowerCase();
    const list = incidents.filter((i) => {
      if (sevFilter !== "all" && i.severity !== sevFilter) return false;
      if (categoryFilter !== "all" && i.category !== categoryFilter) return false;
      if (escalatedOnly && !i.escalated) return false;
      if (q) {
        const hay = `${i.reference} ${i.ward} ${i.landmark} ${i.category} ${i.state}`.toLowerCase();
        if (!hay.includes(q)) return false;
      }
      return true;
    });
    if (sortBy === "priority") return list;
    const tsSec = (i: (typeof list)[number]) => Number((i.t2 ?? i.t1)?.seconds ?? 0n);
    return [...list].sort((a, b) =>
      sortBy === "oldest" ? tsSec(a) - tsSec(b) : tsSec(b) - tsSec(a),
    );
  }, [incidents, sevFilter, categoryFilter, escalatedOnly, searchQuery, sortBy]);

  const counts = useMemo(() => {
    let red = 0;
    let yellow = 0;
    let green = 0;
    for (const i of activeIncidents) {
      if (i.severity === "red") red += 1;
      else if (i.severity === "yellow") yellow += 1;
      else if (i.severity === "green") green += 1;
    }
    return { red, yellow, green };
  }, [activeIncidents]);

  return (
    <div className="min-w-0 space-y-5">
      <section
        aria-label="Operational summary"
        className="grid grid-cols-1 gap-3 min-[24.375rem]:grid-cols-2 sm:grid-cols-3 lg:grid-cols-6"
      >
        <div className="console-card min-w-0 rounded-xl border border-line bg-panel">
          <div className="text-sm font-semibold text-muted">Active incidents</div>
          <div className="mt-1 text-2xl font-bold text-ink tabular-nums">
            {snapshot?.truncated && snapshot.totalActiveCount > 0
              ? snapshot.totalActiveCount
              : activeIncidents.length}
          </div>
        </div>
        <div className="console-card min-w-0 rounded-xl border border-line bg-panel">
          <div className="text-sm font-semibold text-t-red">Red (immediate)</div>
          <div className="mt-1 text-2xl font-bold text-t-red tabular-nums">{counts.red}</div>
        </div>
        <div className="console-card min-w-0 rounded-xl border border-line bg-panel">
          <div className="text-sm font-semibold text-t-yellow">Yellow (urgent)</div>
          <div className="mt-1 text-2xl font-bold text-t-yellow tabular-nums">{counts.yellow}</div>
        </div>
        <div className="console-card min-w-0 rounded-xl border border-line bg-panel">
          <div className="text-sm font-semibold text-t-green">Green (routine)</div>
          <div className="mt-1 text-2xl font-bold text-t-green tabular-nums">{counts.green}</div>
        </div>
        <div className="console-card min-w-0 rounded-xl border border-line bg-panel">
          <div className="text-sm font-semibold text-muted">Responders ready</div>
          <div className="mt-1 text-2xl font-bold text-ink tabular-nums">
            {snapshot?.surge?.available ?? 0}
          </div>
        </div>
        <div className="console-card min-w-0 rounded-xl border border-line bg-panel">
          <div className="text-sm font-semibold text-muted">Clinical gates</div>
          <div className="mt-2 flex flex-wrap gap-2">
            <span className="rounded-full bg-amber-tint px-2 py-1 text-sm font-bold text-t-yellow">
              Tool 4: {snapshot?.tool4Status ?? "pending"}
            </span>
            <span className="rounded-full bg-canvas px-2 py-1 text-sm font-semibold text-muted">
              Cap fwd: {snapshot?.capabilityAwareForwarding ? "on" : "off"}
            </span>
          </div>
        </div>
      </section>

      {(snapshot?.escalations.length ?? 0) > 0 ? (
        <section
          aria-label="Unacknowledged escalations"
          className="console-card rounded-xl border border-t-red/30 bg-red-tint/70"
        >
          <div className="mb-3 flex items-center gap-2 text-base font-bold text-t-red">
            <AlertTriangle className="h-4 w-4" aria-hidden="true" />
            <span>Unacknowledged escalations ({snapshot?.escalations.length})</span>
          </div>
          {ackErr ? (
            <p role="alert" className="mb-2 text-base font-semibold text-t-red">
              {ackErr}
            </p>
          ) : null}
          <div className="grid gap-2 md:grid-cols-2">
            {snapshot?.escalations.map((esc) => (
              <div
                key={`${esc.incidentId}-${esc.seq.toString()}`}
                className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-t-red/20 bg-panel px-3 py-3"
              >
                <div className="min-w-0">
                  <button
                    type="button"
                    onClick={() => setSelectedId(esc.incidentId)}
                    className="font-mono text-base font-bold text-ink underline-offset-2 hover:underline tabular-nums"
                  >
                    {esc.reference}
                  </button>
                  <p className="text-sm font-medium text-muted">
                    {esc.reasons.join(", ")} · {formatElapsed(esc.oldestAt, nowMs)} ago ·{" "}
                    {esc.calls} calls
                  </p>
                </div>
                {canControlDispatch(role) ? (
                  <button
                    type="button"
                    disabled={ackMut.isPending}
                    onClick={() => ackMut.mutate({ incidentId: esc.incidentId, seq: esc.seq })}
                    className="inline-flex shrink-0 items-center gap-2 rounded-lg bg-brand px-3 py-2 text-base font-bold text-lime disabled:opacity-50"
                  >
                    <Check className="h-3.5 w-3.5" aria-hidden="true" />
                    Acknowledge
                  </button>
                ) : null}
              </div>
            ))}
          </div>
        </section>
      ) : null}

      {snapshot?.truncated ? (
        <div
          role="status"
          className="rounded-xl border border-t-yellow/30 bg-amber-tint px-4 py-3 text-base font-semibold text-t-yellow"
        >
          Queue truncated to first {incidents.length} records ({snapshot.totalActiveCount} active
          incidents total).{" "}
          {snapshot.totalActiveCount > activeIncidents.length
            ? "Additional active incidents are omitted from this view"
            : "Additional historical records are omitted from this view"}
          ; local search and filters only narrow the loaded subset.
        </div>
      ) : null}

      <div className="grid min-w-0 gap-5">
        <section
          aria-label="Incident queue"
          className="min-w-0 overflow-hidden rounded-xl border border-line bg-panel"
        >
          <div className="flex flex-wrap items-center justify-between gap-3 border-b border-line px-4 py-3">
            <fieldset
              className="flex flex-wrap items-center gap-1.5 border-0 p-0"
              aria-label="Filter by severity"
            >
              {SEVERITY_FILTERS.map((f) => {
                const active = sevFilter === f;
                return (
                  <button
                    key={f}
                    type="button"
                    onClick={() => setSevFilter(f)}
                    aria-pressed={active}
                    className={`rounded-full border px-3 py-2 text-sm font-bold uppercase tracking-wide transition-colors ${
                      active
                        ? "border-brand bg-brand text-lime"
                        : "border-line bg-canvas text-muted hover:text-ink"
                    }`}
                  >
                    {f}
                  </button>
                );
              })}
            </fieldset>

            <div className="flex flex-wrap items-center gap-2.5">
              <input
                type="search"
                value={searchQuery}
                onChange={(e) => setSearchQuery(e.target.value)}
                placeholder="Search ref, ward, landmark…"
                aria-label="Search incidents"
                className="w-full min-w-[10rem] rounded-lg border border-line-strong bg-canvas px-3 py-2 text-base text-ink sm:w-56"
              />
              <select
                aria-label="Filter by category"
                value={categoryFilter}
                onChange={(e) => setCategoryFilter(e.target.value)}
                className="rounded-lg border border-line-strong bg-canvas px-3 py-2 text-base font-semibold text-ink"
              >
                <option value="all">All categories</option>
                {categories.map((c) => (
                  <option key={c} value={c}>
                    {c}
                  </option>
                ))}
              </select>
              <select
                aria-label="Sort incidents"
                value={sortBy}
                onChange={(e) =>
                  setSortBy(e.target.value as (typeof SORT_OPTIONS)[number]["value"])
                }
                className="rounded-lg border border-line-strong bg-canvas px-3 py-2 text-base font-semibold text-ink"
              >
                {SORT_OPTIONS.map((opt) => (
                  <option key={opt.value} value={opt.value}>
                    {opt.label}
                  </option>
                ))}
              </select>
              <label className="inline-flex items-center gap-2 text-base font-medium text-muted">
                <input
                  type="checkbox"
                  checked={escalatedOnly}
                  onChange={(e) => setEscalatedOnly(e.target.checked)}
                />
                Escalated
              </label>
              <label className="inline-flex items-center gap-2 text-base font-medium text-muted">
                <input
                  type="checkbox"
                  checked={includeTerminal}
                  onChange={(e) => onToggleTerminal(e.target.checked)}
                />
                Show closed
              </label>
              <button
                type="button"
                onClick={() => void onRefresh()}
                className="inline-flex items-center gap-2 rounded-lg border border-line-strong bg-panel px-3 py-2 text-base font-semibold text-ink hover:bg-canvas"
              >
                <RefreshCw className="h-3.5 w-3.5" aria-hidden="true" />
                Refresh
              </button>
            </div>
          </div>

          {snapshot == null ? (
            <p className="px-4 py-10 text-center text-base text-muted">Loading incident queue…</p>
          ) : filtered.length === 0 ? (
            <p className="px-4 py-10 text-center text-base text-muted">
              {incidents.length === 0 && !filtersActive
                ? "No incidents yet."
                : "No incidents match the current filter."}
            </p>
          ) : (
            <div className="overflow-x-auto">
              <table className="w-full min-w-[42rem] text-left text-base">
                <thead className="border-b border-line bg-canvas/70 text-sm font-semibold text-muted">
                  <tr>
                    <th className="px-4 py-3 font-semibold">Reference</th>
                    <th className="px-3 py-3 font-semibold">Severity</th>
                    <th className="px-3 py-3 font-semibold">State</th>
                    <th className="px-3 py-3 font-semibold">Category</th>
                    <th className="px-3 py-3 font-semibold">Ward / Landmark</th>
                    <th className="px-3 py-3 font-semibold">Elapsed</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-line">
                  {filtered.map((inc) => {
                    const meta = severityMeta(inc.severity);
                    return (
                      <tr key={inc.id} className="transition-colors hover:bg-lime-tint/35">
                        <td className="px-4 py-3 font-mono font-bold tabular-nums">
                          <button
                            type="button"
                            onClick={() => setSelectedId(inc.id)}
                            className="text-ink underline-offset-2 hover:underline"
                          >
                            {inc.reference}
                          </button>
                          {inc.absorbedCount > 0 ? (
                            <span className="ml-1.5 rounded bg-canvas px-1.5 py-0.5 text-sm font-semibold text-muted">
                              +{inc.absorbedCount}
                            </span>
                          ) : null}
                        </td>
                        <td className="px-3 py-3">
                          <span
                            className={`inline-block rounded-full border px-2 py-1 text-sm font-bold ${meta.className}`}
                          >
                            {meta.label}
                          </span>
                        </td>
                        <td className="px-3 py-3 text-base font-medium text-ink">
                          {inc.state}
                          {inc.escalated ? (
                            <span className="ml-1.5 text-t-red font-bold">Escalated</span>
                          ) : null}
                        </td>
                        <td className="px-3 py-3 text-base text-muted">
                          {inc.category || "—"}
                          {inc.ageBand ? ` · ${inc.ageBand}` : ""}
                        </td>
                        <td className="px-3 py-3 text-base text-ink">
                          {inc.ward || "—"}
                          {inc.landmark ? (
                            <span className="block text-muted">{inc.landmark}</span>
                          ) : null}
                        </td>
                        <td className="px-3 py-3 text-base font-semibold text-ink tabular-nums">
                          {formatElapsed(inc.t2 ?? inc.t1, nowMs)}
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          )}
        </section>

        <FacilityMap
          gazetteer={gazQuery.data}
          incidents={filtered}
          onSelectIncident={(id) => setSelectedId(id)}
        />
      </div>

      <IncidentDrawer
        incidentId={selectedId}
        role={role}
        onClose={() => setSelectedId(null)}
        onMutated={() => void onRefresh()}
      />
    </div>
  );
}
