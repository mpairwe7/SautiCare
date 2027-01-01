import { useQuery } from "@tanstack/react-query";
import { Download } from "lucide-react";
import { useState } from "react";
import type { GetFinancingSummaryResponse, GetMoHReportResponse } from "../gen/sauti/v1/console_pb";
import { consoleClient } from "../lib/client";
import { currentUgandaFY, downloadTextFile, formatSeconds, formatUGX } from "../lib/format";
import { Badge } from "../ui/Badge";
import { Button } from "../ui/Button";
import { type Column, DataTable } from "../ui/DataTable";
import { SelectField } from "../ui/Field";
import { OutcomeNotice, useOutcome } from "../ui/Notice";
import { Panel } from "../ui/Panel";
import { QueryState } from "../ui/QueryState";
import { Stat, StatGrid } from "../ui/Stat";
import { StartGatesPanel, type StartGatesSnapshot } from "./StartGates";

function buildFYOptions(): { value: string; label: string }[] {
  const start = Number.parseInt(currentUgandaFY().slice(2, 6), 10);
  const base = Number.isFinite(start) ? start : 2026;
  return [-1, 0, 1].map((offset) => {
    const y = base + offset;
    const fy = `FY${y}/${String((y + 1) % 100).padStart(2, "0")}`;
    return { value: fy, label: fy };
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

interface IntervalRow {
  name: string;
  stats: GetMoHReportResponse["callToDispatch"];
}

const INTERVAL_COLUMNS: Column<IntervalRow>[] = [
  { header: "Interval", rowHeader: true, wide: true, selfEvident: true, cell: (r) => r.name },
  { header: "Count", cell: (r) => r.stats?.count ?? "—" },
  {
    header: "Median",
    cell: (r) => (r.stats?.count ? formatSeconds(r.stats.medianSeconds) : "—"),
  },
  { header: "p90", cell: (r) => (r.stats?.count ? formatSeconds(r.stats.p90Seconds) : "—") },
];

function MoHReport({ rep }: { rep: GetMoHReportResponse }) {
  return (
    <div className="space-y-5">
      {rep.disclaimer ? <p className="text-muted">{rep.disclaimer}</p> : null}
      <StatGrid label="Strategic Plan II indicators">
        <Stat label={`Total caseload (${rep.dhis2Period})`} value={rep.caseloadTotal} />
        <Stat
          label="Ambulance arrival % (SI 3.11)"
          value={rep.knownTransportTotal > 0 ? `${rep.ambulanceArrivalPct.toFixed(1)}%` : null}
          note={`MoH baseline ${rep.mohSp2BaselinePct}%, 2030 target ${rep.mohSp2Target2030Pct}%`}
        />
        <Stat
          label="Obstetric / Newborn"
          value={`${rep.obstetricIncidents} / ${rep.newbornIncidents}`}
        />
        <Stat
          label="HNAP dupes / outbreaks"
          value={`${rep.mergedDuplicateCalls} / ${rep.outbreakFlagged}`}
        />
      </StatGrid>

      <div className="grid min-w-0 items-start gap-5 lg:grid-cols-2">
        <Panel title="Pre-hospital time intervals">
          <DataTable
            caption="Pre-hospital time intervals"
            stack="narrow"
            columns={INTERVAL_COLUMNS}
            rowKey={(r) => r.name}
            rows={[
              { name: "T1 → T2 Call to dispatch", stats: rep.callToDispatch },
              { name: "T2 → T3 Dispatch to alert", stats: rep.dispatchToAlert },
              { name: "T2 → T4 Dispatch to accept", stats: rep.dispatchToAccept },
              { name: "T2 → T5 Dispatch to scene", stats: rep.dispatchToScene },
              { name: "T5 → T6 Scene care", stats: rep.sceneCare },
              { name: "T6 → T7 Scene to facility", stats: rep.sceneToFacility },
              { name: "T1 → T7 Call to facility", stats: rep.callToFacility },
            ]}
          />
        </Panel>

        <Panel
          title="MPDSR surveillance"
          description={
            rep.outcomesAvailable
              ? undefined
              : "Clinical outcome fields are not yet collected (outcomes_available: false). Death counts remain unavailable rather than reported as zero."
          }
        >
          <dl className="divide-y divide-line tabular-nums">
            {[
              { term: "Maternal deaths", count: rep.maternalDeaths },
              { term: "Stillbirths", count: rep.stillbirths },
              { term: "Neonatal deaths", count: rep.neonatalDeaths },
            ].map(({ term, count }) => (
              <div key={term} className="flex items-baseline justify-between gap-4 py-2">
                <dt className="text-muted">{term}</dt>
                <dd className="font-bold text-ink">{count?.display ?? "unavailable"}</dd>
              </div>
            ))}
          </dl>
        </Panel>
      </div>
    </div>
  );
}

function Financing({ fin }: { fin: GetFinancingSummaryResponse }) {
  const pendingM3 = fin.disclaimer.includes("M3 arrival corroboration");
  return (
    <Panel
      title={`Health financing & verified RBF claims (${fin.currency})`}
      description={
        fin.disclaimer ||
        (pendingM3
          ? "M3 arrival corroboration is pending; RBF verified claim counts are unavailable until arrival-grade and audit-reference evidence are wired."
          : undefined)
      }
      aside={<Badge tone="green">Caller fee: {formatUGX(fin.callerFeeUgx)}</Badge>}
    >
      <StatGrid label="Health financing">
        <Stat
          label="Total observed cost"
          value={formatUGX(fin.totalCostUgx)}
          note={`USD ${fin.totalCostUsd.toFixed(2)}`}
        />
        <Stat label="Cost / incident" value={formatUGX(fin.costPerIncidentUgx)} />
        <Stat
          label="RBF verified referrals"
          value={pendingM3 ? null : fin.rbfVerifiedTotal}
          note={pendingM3 ? "Pending M3" : undefined}
        />
        <Stat
          label="RBF excluded (unverified / no audit)"
          value={`${fin.rbfExcludedUnverified} / ${fin.rbfExcludedMissingAudit}`}
        />
      </StatGrid>
    </Panel>
  );
}

/** A report over a year of cases takes longer than an answer to a press. */
const EXPORT_WITHIN_MS = 60_000;

export function ReportsView() {
  const [fy, setFy] = useState(() => currentUgandaFY());
  const [quarter, setQuarter] = useState<(typeof QUARTER_OPTIONS)[number]["value"]>("");
  const [exporting, setExporting] = useState(false);
  const outcome = useOutcome();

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
  const gatesQuery = useQuery({
    queryKey: ["ops-snapshot-gates"],
    queryFn: async () => {
      const res = await fetch("/api/v1/ops/snapshot", {
        credentials: "same-origin",
        headers: { Accept: "application/json" },
        signal: AbortSignal.timeout(15_000),
      });
      if (!res.ok) {
        throw new Error(`ops snapshot failed (${res.status})`);
      }
      return (await res.json()) as StartGatesSnapshot;
    },
    refetchInterval: 10_000,
  });

  const handleDownloadCSV = async () => {
    setExporting(true);
    try {
      const params = new URLSearchParams({ fy, min_cell_size: "5" });
      if (quarter) params.set("quarter", quarter);
      const res = await fetch(`/api/v1/reports/moh-sp2.csv?${params.toString()}`, {
        credentials: "same-origin",
        signal: AbortSignal.timeout(EXPORT_WITHIN_MS),
      });
      if (!res.ok) throw new Error(`The server answered ${res.status}`);
      const period = mohQuery.data?.dhis2Period || fy.replace("/", "-");
      const name = `sauti-moh-sp2-${period}.csv`;
      downloadTextFile(name, await res.text(), "text/csv;charset=utf-8");
      outcome.succeed(`${name} downloaded.`);
    } catch (err) {
      outcome.fail(err, "CSV export");
    } finally {
      setExporting(false);
    }
  };

  return (
    <div className="min-w-0 space-y-5">
      <Panel
        title="MoH Strategic Plan II & Financing (2025/26–2029/30)"
        description="Observed operational metrics only (Model Card §6). Zero caller fees. MoH MPDSR cells below 5 are suppressed (R15). Caseload totals and financing incident counts stay raw observed numbers. Laboratory reports while the protocol is pending or a gated flag is on. This is not a production evaluation."
        aside={
          <div className="flex flex-wrap items-end gap-2">
            <SelectField
              label="Financial year"
              hideLabel
              options={FY_OPTIONS}
              value={fy}
              onChange={setFy}
            />
            <SelectField
              label="Quarter"
              hideLabel
              options={QUARTER_OPTIONS}
              value={quarter}
              onChange={setQuarter}
            />
            {mohQuery.data ? (
              <Button
                variant="primary"
                icon={Download}
                busy={exporting}
                onClick={() => void handleDownloadCSV()}
              >
                DHIS2 CSV
              </Button>
            ) : null}
          </div>
        }
      />
      <OutcomeNotice controls={outcome} />

      <QueryState
        query={gatesQuery}
        loading="Loading start gates…"
        failed="Unable to load start gates."
      >
        <StartGatesPanel gates={gatesQuery.data} />
      </QueryState>

      <QueryState
        query={mohQuery}
        loading="Loading MoH Strategic Plan II report…"
        failed={
          <>
            Reporting store is unavailable in this session. Configure{" "}
            <code className="font-mono">SAUTI_OP_READONLY_DSN</code> to enable live MoH SP II and
            UGX financing analytics.
          </>
        }
      >
        {mohQuery.data ? <MoHReport rep={mohQuery.data} /> : null}
      </QueryState>

      <QueryState
        query={finQuery}
        loading="Loading health financing summary…"
        failed="Unable to load health financing summary."
      >
        {finQuery.data ? <Financing fin={finQuery.data} /> : null}
      </QueryState>
    </div>
  );
}
