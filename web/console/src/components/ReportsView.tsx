import { useQuery } from "@tanstack/react-query";
import { Download } from "lucide-react";
import { useState } from "react";
import { consoleClient } from "../lib/client";
import { currentUgandaFY, downloadTextFile, formatSeconds, formatUGX } from "../lib/format";

function buildFYOptions(): string[] {
  const current = currentUgandaFY();
  const start = Number.parseInt(current.slice(2, 6), 10);
  const base = Number.isFinite(start) ? start : 2026;
  return [-1, 0, 1].map((offset) => {
    const y = base + offset;
    return `FY${y}/${String((y + 1) % 100).padStart(2, "0")}`;
  });
}

const FY_OPTIONS = buildFYOptions();
const QUARTER_OPTIONS = [
  { value: "", label: "Full FY" },
  { value: "Q1", label: "Q1 (Jul–Sep)" },
  { value: "Q2", label: "Q2 (Oct–Dec)" },
  { value: "Q3", label: "Q3 (Jan–Mar)" },
  { value: "Q4", label: "Q4 (Apr–Jun)" },
] as const;

export function ReportsView() {
  const [fy, setFy] = useState<string>(() => currentUgandaFY());
  const [quarter, setQuarter] = useState<string>("");
  const [downloadErr, setDownloadErr] = useState<string | null>(null);

  const mohQuery = useQuery({
    queryKey: ["moh-report", fy, quarter],
    queryFn: async () => consoleClient.getMoHReport({ fiscalYear: fy, quarter, minCellSize: 5 }),
  });

  const monthsActive = quarter === "" ? 12 : 3;
  const finQuery = useQuery({
    queryKey: ["financing", fy, quarter, monthsActive],
    queryFn: async () =>
      consoleClient.getFinancingSummary({
        fiscalYear: fy,
        quarter,
        monthsActive,
        trainedResponders: 0,
      }),
  });

  const handleDownloadCSV = async () => {
    setDownloadErr(null);
    try {
      const params = new URLSearchParams({ fy, min_cell_size: "5" });
      if (quarter) params.set("quarter", quarter);
      const res = await fetch(`/api/v1/reports/moh-sp2.csv?${params.toString()}`, {
        credentials: "same-origin",
      });
      if (!res.ok) {
        setDownloadErr(`CSV export failed (${res.status})`);
        return;
      }
      const csv = await res.text();
      const period = mohQuery.data?.dhis2Period || fy.replace("/", "-");
      downloadTextFile(`sauti-moh-sp2-${period}.csv`, csv, "text/csv;charset=utf-8");
    } catch {
      setDownloadErr("Unable to download DHIS2 CSV.");
    }
  };

  const rep = mohQuery.data;
  const fin = finQuery.data;

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-line bg-panel px-5 py-4">
        <div>
          <h2 className="text-base font-bold text-ink">
            MoH Strategic Plan II &amp; Financing (2025/26–2029/30)
          </h2>
          <p className="text-xs text-muted">
            Observed operational metrics only (Model Card §6). Zero caller fees. Cells below 5 are
            suppressed (R15).
          </p>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <select
            aria-label="Financial year"
            value={fy}
            onChange={(e) => setFy(e.target.value)}
            className="rounded-lg border border-line-strong bg-canvas px-3 py-1.5 text-sm font-semibold text-ink"
          >
            {FY_OPTIONS.map((f) => (
              <option key={f} value={f}>
                {f}
              </option>
            ))}
          </select>
          <select
            aria-label="Quarter"
            value={quarter}
            onChange={(e) => setQuarter(e.target.value)}
            className="rounded-lg border border-line-strong bg-canvas px-3 py-1.5 text-sm font-semibold text-ink"
          >
            {QUARTER_OPTIONS.map((q) => (
              <option key={q.value} value={q.value}>
                {q.label}
              </option>
            ))}
          </select>
          <button
            type="button"
            onClick={() => void handleDownloadCSV()}
            disabled={!rep}
            className="inline-flex items-center gap-1.5 rounded-lg bg-brand px-3.5 py-1.5 text-sm font-bold text-lime disabled:opacity-40"
          >
            <Download className="h-4 w-4" aria-hidden="true" />
            DHIS2 CSV
          </button>
        </div>
      </div>

      {downloadErr ? (
        <p role="alert" className="text-xs font-semibold text-t-red">
          {downloadErr}
        </p>
      ) : null}

      {mohQuery.isLoading ? (
        <div className="rounded-xl border border-line bg-panel p-5 text-sm text-muted">
          Loading MoH Strategic Plan II report…
        </div>
      ) : mohQuery.isError ? (
        <div
          role="alert"
          className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-line bg-panel p-5 text-sm text-muted"
        >
          <span>
            Reporting store is unavailable in this session. Configure{" "}
            <code className="font-mono text-ink">SAUTI_OP_READONLY_DSN</code> to enable live MoH SP
            II and UGX financing analytics.
          </span>
          <button
            type="button"
            onClick={() => void mohQuery.refetch()}
            className="rounded border border-line-strong px-2.5 py-1 text-xs font-semibold text-ink hover:bg-canvas"
          >
            Retry
          </button>
        </div>
      ) : rep ? (
        <>
          <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
            <div className="rounded-xl border border-line bg-panel px-4 py-3">
              <div className="text-xs text-muted">Total caseload ({rep.dhis2Period})</div>
              <div className="mt-1 text-2xl font-extrabold text-ink tabular-nums">
                {rep.caseloadTotal}
              </div>
            </div>
            <div className="rounded-xl border border-line bg-panel px-4 py-3">
              <div className="text-xs text-muted">Ambulance arrival % (SI 3.11)</div>
              <div className="mt-1 text-2xl font-extrabold text-ink tabular-nums">
                {rep.knownTransportTotal > 0 ? `${rep.ambulanceArrivalPct.toFixed(1)}%` : "—"}
              </div>
              <div className="text-[11px] text-muted tabular-nums">
                MoH baseline {rep.mohSp2BaselinePct}% → 2030 target {rep.mohSp2Target2030Pct}%
              </div>
            </div>
            <div className="rounded-xl border border-line bg-panel px-4 py-3">
              <div className="text-xs text-muted">Obstetric / Newborn</div>
              <div className="mt-1 text-2xl font-extrabold text-ink tabular-nums">
                {rep.obstetricIncidents} / {rep.newbornIncidents}
              </div>
            </div>
            <div className="rounded-xl border border-line bg-panel px-4 py-3">
              <div className="text-xs text-muted">HNAP dupes / outbreaks</div>
              <div className="mt-1 text-2xl font-extrabold text-ink tabular-nums">
                {rep.mergedDuplicateCalls} / {rep.outbreakFlagged}
              </div>
            </div>
          </div>

          <div className="grid gap-5 lg:grid-cols-2">
            <section className="rounded-xl border border-line bg-panel p-5">
              <h3 className="text-sm font-bold text-ink">Pre-hospital time intervals</h3>
              <table className="mt-3 w-full text-left text-xs tabular-nums">
                <thead className="border-b border-line text-muted">
                  <tr>
                    <th className="py-2 pr-3 font-semibold">Interval</th>
                    <th className="py-2 pr-3 font-semibold">Count</th>
                    <th className="py-2 pr-3 font-semibold">Median</th>
                    <th className="py-2 font-semibold">p90</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-line">
                  {[
                    { name: "T1 → T2 Call to dispatch", s: rep.callToDispatch },
                    { name: "T2 → T3 Dispatch to alert", s: rep.dispatchToAlert },
                    { name: "T2 → T4 Dispatch to accept", s: rep.dispatchToAccept },
                    { name: "T2 → T5 Dispatch to scene", s: rep.dispatchToScene },
                    { name: "T5 → T6 Scene care", s: rep.sceneCare },
                    { name: "T6 → T7 Scene to facility", s: rep.sceneToFacility },
                    { name: "T1 → T7 Call to facility", s: rep.callToFacility },
                  ].map((row) => (
                    <tr key={row.name}>
                      <td className="py-2 pr-3 font-medium text-ink">{row.name}</td>
                      <td className="py-2 pr-3 text-muted">{row.s?.count ?? 0}</td>
                      <td className="py-2 pr-3">{formatSeconds(row.s?.medianSeconds ?? 0)}</td>
                      <td className="py-2">{formatSeconds(row.s?.p90Seconds ?? 0)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </section>

            <section className="rounded-xl border border-line bg-panel p-5">
              <h3 className="text-sm font-bold text-ink">MPDSR surveillance</h3>
              {!rep.outcomesAvailable ? (
                <p className="mt-2 rounded-lg border border-line bg-canvas px-3 py-2 text-xs text-muted">
                  Clinical outcome fields are not yet collected (
                  <code>outcomes_available: false</code>). Death counts remain unavailable rather
                  than reported as zero.
                </p>
              ) : null}
              <dl className="mt-3 grid grid-cols-3 gap-2 text-xs tabular-nums">
                <div className="rounded-lg border border-line p-3">
                  <dt className="text-muted">Maternal deaths</dt>
                  <dd className="mt-1 font-bold text-ink">
                    {rep.maternalDeaths?.display ?? "unavailable"}
                  </dd>
                </div>
                <div className="rounded-lg border border-line p-3">
                  <dt className="text-muted">Stillbirths</dt>
                  <dd className="mt-1 font-bold text-ink">
                    {rep.stillbirths?.display ?? "unavailable"}
                  </dd>
                </div>
                <div className="rounded-lg border border-line p-3">
                  <dt className="text-muted">Neonatal deaths</dt>
                  <dd className="mt-1 font-bold text-ink">
                    {rep.neonatalDeaths?.display ?? "unavailable"}
                  </dd>
                </div>
              </dl>
            </section>
          </div>
        </>
      ) : null}

      {finQuery.isLoading ? (
        <section className="rounded-xl border border-line bg-panel p-5 text-sm text-muted">
          Loading health financing summary…
        </section>
      ) : finQuery.isError ? (
        <section
          role="alert"
          className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-line bg-panel p-5 text-sm text-t-red"
        >
          <span>Unable to load health financing summary.</span>
          <button
            type="button"
            onClick={() => void finQuery.refetch()}
            className="rounded border border-line-strong px-2.5 py-1 text-xs font-semibold text-ink hover:bg-canvas"
          >
            Retry
          </button>
        </section>
      ) : fin ? (
        <section className="rounded-xl border border-line bg-panel p-5">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h3 className="text-sm font-bold text-ink">
              Health financing &amp; verified RBF claims ({fin.currency})
            </h3>
            <span className="rounded-full bg-green-tint px-2.5 py-0.5 text-xs font-bold text-t-green">
              Caller fee: {formatUGX(fin.callerFeeUgx)}
            </span>
          </div>
          {fin.disclaimer.includes("M3 arrival corroboration") ? (
            <p className="mt-2 rounded-lg border border-line bg-canvas px-3 py-2 text-xs text-muted">
              M3 arrival corroboration is pending; RBF verified claim counts are unavailable until
              arrival-grade and audit-reference evidence are wired.
            </p>
          ) : null}
          <div className="mt-3 grid gap-3 sm:grid-cols-2 lg:grid-cols-4 text-xs tabular-nums">
            <div className="rounded-lg border border-line p-3">
              <div className="text-muted">Total observed cost</div>
              <div className="mt-1 text-lg font-extrabold text-ink">
                {formatUGX(fin.totalCostUgx)}
              </div>
              <div className="text-muted">USD {fin.totalCostUsd.toFixed(2)}</div>
            </div>
            <div className="rounded-lg border border-line p-3">
              <div className="text-muted">Cost / incident</div>
              <div className="mt-1 text-lg font-extrabold text-ink">
                {formatUGX(fin.costPerIncidentUgx)}
              </div>
            </div>
            <div className="rounded-lg border border-line p-3">
              <div className="text-muted">RBF verified referrals</div>
              <div
                className={`mt-1 text-lg font-extrabold ${
                  fin.disclaimer.includes("M3 arrival corroboration")
                    ? "text-muted"
                    : "text-t-green"
                }`}
              >
                {fin.disclaimer.includes("M3 arrival corroboration")
                  ? "Pending M3"
                  : fin.rbfVerifiedTotal}
              </div>
            </div>
            <div className="rounded-lg border border-line p-3">
              <div className="text-muted">RBF excluded (unverified / no audit)</div>
              <div className="mt-1 text-lg font-extrabold text-ink">
                {fin.rbfExcludedUnverified} / {fin.rbfExcludedMissingAudit}
              </div>
            </div>
          </div>
        </section>
      ) : null}
    </div>
  );
}
