import { useMutation, useQuery } from "@tanstack/react-query";
import { Check, RefreshCw, TriangleAlert } from "lucide-react";
import { useMemo, useRef, useState } from "react";
import type { BoardSnapshot, EscalationItem, IncidentSummary } from "../gen/sauti/v1/console_pb";
import { type ConsoleRole, canControlDispatch } from "../lib/auth";
import { consoleClient } from "../lib/client";
import { labelFor, labelList } from "../lib/labels";
import { SETTLE_MS, useSettled, useStandsStill } from "../lib/useSettled";
import { Badge, SeverityBadge } from "../ui/Badge";
import { Button, LinkButton } from "../ui/Button";
import { type Column, DataTable } from "../ui/DataTable";
import { Elapsed } from "../ui/Elapsed";
import { CheckboxField, SelectField, TextField, ToggleGroup } from "../ui/Field";
import { Notice, type OutcomeControls, OutcomeNotice, useOutcome } from "../ui/Notice";
import { Panel } from "../ui/Panel";
import { Empty } from "../ui/QueryState";
import { Stat, StatGrid } from "../ui/Stat";
import { EmsBadges } from "./EmsIncident";
import { ErrorBoundary } from "./ErrorBoundary";
import { FacilityMap } from "./FacilityMap";
import { digitsOf, FindCase, typedReference } from "./FindCase";
import { IncidentDrawer } from "./IncidentDrawer";

interface BoardViewProps {
  snapshot: BoardSnapshot | null;
  role: ConsoleRole | undefined;
  includeTerminal: boolean;
  onToggleTerminal: (next: boolean) => void;
  /** Resolves to false when the board could not be read. */
  onRefresh: () => Promise<boolean>;
  /** Open from the start, when a sign-in came back to it. */
  initialIncidentId?: string | null;
}

const NO_INCIDENTS: IncidentSummary[] = [];

const SEVERITY_FILTERS = [
  { value: "all", label: "All" },
  { value: "red", label: "Red" },
  { value: "yellow", label: "Yellow" },
  { value: "green", label: "Green" },
] as const;

const SORT_OPTIONS = [
  { value: "priority", label: "Severity, then T2" },
  { value: "oldest", label: "Longest elapsed" },
  { value: "newest", label: "Newest first" },
] as const;

interface Filters {
  severity: (typeof SEVERITY_FILTERS)[number]["value"];
  category: string;
  escalatedOnly: boolean;
  search: string;
  sort: (typeof SORT_OPTIONS)[number]["value"];
}

const NO_FILTERS: Filters = {
  severity: "all",
  category: "all",
  escalatedOnly: false,
  search: "",
  sort: "priority",
};

function applyFilters(incidents: IncidentSummary[], f: Filters): IncidentSummary[] {
  const q = f.search.trim().toLowerCase();
  const digits = digitsOf(q);
  const list = incidents.filter((i) => {
    if (f.severity !== "all" && i.severity !== f.severity) return false;
    if (f.category !== "all" && i.category !== f.category) return false;
    if (f.escalatedOnly && !i.escalated) return false;
    if (!q) return true;
    if (digits && digitsOf(i.reference).includes(digits)) return true;
    const text = [i.reference, i.ward, i.landmark, labelFor(i.category), labelFor(i.state)];
    return text.join(" ").toLowerCase().includes(q);
  });
  // The server already orders by severity, then T2.
  if (f.sort === "priority") return list;
  const startedAt = (i: IncidentSummary) => Number((i.t2 ?? i.t1)?.seconds ?? 0n);
  const direction = f.sort === "oldest" ? 1 : -1;
  return list.sort((a, b) => direction * (startedAt(a) - startedAt(b)));
}

function queueColumns(onOpen: (id: string) => void): Column<IncidentSummary>[] {
  return [
    {
      header: "Reference",
      rowHeader: true,
      selfEvident: true,
      cell: (i) => (
        <span className="flex flex-wrap items-center gap-x-2">
          <LinkButton onClick={() => onOpen(i.id)} className="whitespace-nowrap font-mono">
            {i.reference}
          </LinkButton>
          {i.absorbedCount > 0 ? <Badge>+{i.absorbedCount} merged</Badge> : null}
        </span>
      ),
    },
    {
      header: "Severity",
      selfEvident: true,
      cell: (i) => <SeverityBadge severity={i.severity} />,
    },
    {
      header: "State",
      cell: (i) => (
        <span className="flex flex-wrap items-center gap-x-2 gap-y-1 font-medium">
          {labelFor(i.state)}
          {i.escalated ? <Badge tone="red">Escalated</Badge> : null}
          <EmsBadges incident={i} />
        </span>
      ),
    },
    {
      header: "Elapsed",
      cell: (i) => (
        <span className="whitespace-nowrap font-semibold">
          <Elapsed since={i.t2 ?? i.t1} />
        </span>
      ),
    },
    {
      header: "Ward / Landmark",
      wide: true,
      cell: (i) => (
        <>
          {i.ward || "—"}
          {i.landmark ? <span className="block text-muted">{i.landmark}</span> : null}
        </>
      ),
    },
    {
      header: "Category",
      wide: true,
      cell: (i) => (
        <span className="text-muted">
          {i.category ? labelFor(i.category) : "—"}
          {i.ageBand ? ` · ${labelFor(i.ageBand)}` : ""}
        </span>
      ),
    },
  ];
}

/** Each button waits for its own answer, so one that does not come holds up no other. */
function AcknowledgeButton({
  escalation,
  settled,
  outcome,
  onAcknowledged,
}: {
  escalation: EscalationItem;
  settled: boolean;
  outcome: OutcomeControls;
  onAcknowledged: () => void;
}) {
  const ref = useRef<HTMLButtonElement | null>(null);
  const standsStill = useStandsStill(ref, SETTLE_MS);
  const { incidentId, reference, seq } = escalation;
  const { mutate, isPending } = useMutation({
    mutationFn: async () => {
      await consoleClient.acknowledgeEscalation({ incidentId, seq });
    },
    onSuccess: () => {
      outcome.succeed(`Escalation on ${reference} acknowledged.`);
      onAcknowledged();
    },
    onError: (err) => outcome.fail(err, `Acknowledge ${reference}`),
  });
  return (
    <Button
      ref={ref}
      variant="primary"
      icon={Check}
      busy={isPending || !settled}
      onClick={(e) => {
        // A key press (detail 0) goes to the focused button, wherever it has moved.
        if (e.detail === 0 || standsStill()) mutate();
      }}
    >
      Acknowledge<span className="sr-only"> {reference}</span>
    </Button>
  );
}

function Escalations({
  items,
  role,
  outcome,
  onOpen,
  onRefresh,
}: {
  items: EscalationItem[];
  role: ConsoleRole | undefined;
  outcome: OutcomeControls;
  onOpen: (id: string) => void;
  onRefresh: () => Promise<boolean>;
}) {
  const groupRef = useRef<HTMLDivElement | null>(null);
  // Cards move when one arrives or leaves. A press already on its way must not
  // acknowledge an escalation that has just slid under the pointer.
  const settled = useSettled(items.map((i) => `${i.incidentId}-${i.seq}`).join(), SETTLE_MS);
  const onAcknowledged = () => {
    // The pressed button is about to go, and focus would fall to the top of the page.
    if (groupRef.current?.contains(document.activeElement)) {
      groupRef.current.focus({ preventScroll: true });
    }
    void onRefresh();
  };

  return (
    // biome-ignore lint/a11y/useSemanticElements: a fieldset is for form controls
    <div
      ref={groupRef}
      role="group"
      aria-label="Escalations"
      tabIndex={-1}
      className={items.length > 0 || outcome.outcome ? "space-y-4" : "sr-only"}
    >
      {items.length > 0 ? (
        <Panel title={`Unacknowledged escalations (${items.length})`} icon={TriangleAlert} urgent>
          <ul className="grid gap-2 md:grid-cols-2">
            {items.map((esc) => (
              <li
                key={`${esc.incidentId}-${esc.seq}`}
                className="flex flex-wrap items-center justify-between gap-x-3 gap-y-2 rounded-lg bg-red-tint px-3 py-2"
              >
                <div className="min-w-0 flex-1 basis-48">
                  <span className="flex flex-wrap items-center gap-x-2">
                    <LinkButton onClick={() => onOpen(esc.incidentId)} className="font-mono">
                      {esc.reference}
                    </LinkButton>
                    <SeverityBadge severity={esc.severity} />
                  </span>
                  <p className="font-medium text-ink tabular-nums">
                    {labelList(esc.reasons)}
                    <span className="block text-muted">
                      <Elapsed since={esc.oldestAt} /> ago · {esc.calls} calls
                    </span>
                  </p>
                </div>
                {canControlDispatch(role) ? (
                  <AcknowledgeButton
                    escalation={esc}
                    settled={settled}
                    outcome={outcome}
                    onAcknowledged={onAcknowledged}
                  />
                ) : null}
              </li>
            ))}
          </ul>
        </Panel>
      ) : null}
      {/* Below the cards, so that a result never moves one under the pointer. */}
      <OutcomeNotice controls={outcome} docked />
    </div>
  );
}

function Summary({ snapshot }: { snapshot: BoardSnapshot | null }) {
  const active = snapshot?.incidents.filter((i) => i.state !== "closed" && i.state !== "merged");
  // Before the first snapshot nothing is known, and "0 red" would be a false all-clear.
  const count = (severity: string) =>
    active ? active.filter((i) => i.severity === severity).length : null;
  const partial = snapshot?.truncated ? "in loaded rows" : undefined;
  const total = snapshot?.truncated ? snapshot.totalActiveCount : active?.length;
  return (
    <StatGrid label="Operational summary">
      <Stat label="Active incidents" value={total ?? null} />
      <Stat label="Red (immediate)" value={count("red")} tone="red" note={partial} />
      <Stat label="Yellow (urgent)" value={count("yellow")} tone="yellow" note={partial} />
      <Stat label="Green (routine)" value={count("green")} tone="green" note={partial} />
      <Stat label="Responders ready" value={snapshot?.surge?.available ?? null} />
      <Stat
        label="Clinical gates"
        value={
          snapshot ? (
            <span className="block text-base font-semibold">
              Tool 4: {snapshot.tool4Status || "pending"}
              <span className="block text-muted">
                Capability forwarding (console flag):{" "}
                {snapshot.capabilityAwareForwarding ? "on" : "off"}
              </span>
            </span>
          ) : null
        }
      />
    </StatGrid>
  );
}

export function BoardView({
  snapshot,
  role,
  includeTerminal,
  onToggleTerminal,
  onRefresh,
  initialIncidentId = null,
}: BoardViewProps) {
  const [filters, setFilters] = useState(NO_FILTERS);
  const [selectedId, setSelectedId] = useState(initialIncidentId);
  const [refreshing, setRefreshing] = useState(false);
  const outcome = useOutcome(onRefresh);
  const change = (patch: Partial<Filters>) => setFilters((prev) => ({ ...prev, ...patch }));

  const gazQuery = useQuery({
    queryKey: ["gazetteer"],
    queryFn: async () => consoleClient.getGazetteer({}),
    staleTime: 60_000,
  });

  const incidents = snapshot?.incidents ?? NO_INCIDENTS;
  const activeLoaded = incidents.filter((i) => i.state !== "closed" && i.state !== "merged").length;
  const filtered = useMemo(() => applyFilters(incidents, filters), [incidents, filters]);
  const columns = useMemo(() => queueColumns(setSelectedId), []);
  const categories = useMemo(() => {
    const codes = [...new Set(incidents.map((i) => i.category).filter(Boolean))].sort();
    return [
      { value: "all", label: "All categories" },
      ...codes.map((value) => ({ value, label: labelFor(value) })),
    ];
  }, [incidents]);
  const filtersActive =
    filters.severity !== "all" ||
    filters.category !== "all" ||
    filters.escalatedOnly ||
    filters.search.trim() !== "";

  const refresh = async () => {
    setRefreshing(true);
    const read = await onRefresh();
    setRefreshing(false);
    if (!read) {
      outcome.fail(new Error("The board shows the last data received."), "Board refresh");
    }
  };

  return (
    <div className="min-w-0 space-y-4">
      <Escalations
        items={snapshot?.escalations ?? []}
        role={role}
        outcome={outcome}
        onOpen={setSelectedId}
        onRefresh={onRefresh}
      />
      <Summary snapshot={snapshot} />

      {snapshot?.truncated ? (
        <div role="status">
          <Notice tone="warning">
            Queue truncated to first {incidents.length} records ({snapshot.totalActiveCount} active
            incidents total).{" "}
            {snapshot.totalActiveCount > activeLoaded
              ? "Additional active incidents are omitted from this view."
              : "Additional historical records are omitted from this view."}{" "}
            Search and filters only narrow the records loaded here.
          </Notice>
        </div>
      ) : null}

      <Panel
        title="Incident queue"
        aside={
          <Button icon={RefreshCw} busy={refreshing} onClick={() => void refresh()}>
            Refresh
          </Button>
        }
      >
        <div className="flex flex-col gap-3 pb-3 lg:flex-row lg:flex-wrap lg:items-center">
          <ToggleGroup
            label="Filter by severity"
            options={SEVERITY_FILTERS}
            value={filters.severity}
            onChange={(severity) => change({ severity })}
          />
          <TextField
            type="search"
            label="Search incidents"
            hideLabel
            placeholder="Search ref, ward, landmark…"
            value={filters.search}
            onChange={(e) => change({ search: e.target.value })}
            className="lg:w-64"
          />
          <div className="grid grid-cols-2 gap-3 lg:flex">
            <SelectField
              label="Filter by category"
              hideLabel
              options={categories}
              value={filters.category}
              onChange={(category) => change({ category })}
            />
            <SelectField
              label="Sort incidents"
              hideLabel
              options={SORT_OPTIONS}
              value={filters.sort}
              onChange={(sort) => change({ sort })}
            />
          </div>
          <div className="flex flex-wrap gap-x-5">
            <CheckboxField
              label="Escalated"
              checked={filters.escalatedOnly}
              onChange={(e) => change({ escalatedOnly: e.target.checked })}
            />
            <CheckboxField
              label="Show closed"
              checked={includeTerminal}
              onChange={(e) => onToggleTerminal(e.target.checked)}
            />
          </div>
          <p role="status" className="text-muted tabular-nums lg:ml-auto">
            {snapshot && filtersActive ? `Showing ${filtered.length} of ${incidents.length}` : ""}
          </p>
        </div>
        <FindCase
          reference={filtered.length === 0 ? typedReference(filters.search) : ""}
          onOpen={setSelectedId}
        />

        {snapshot === null ? (
          <Empty>
            Waiting for the incident queue. Nothing has been received yet, so do not read this as an
            empty queue.
          </Empty>
        ) : filtered.length > 0 ? (
          <DataTable
            caption="Incident queue"
            columns={columns}
            rows={filtered}
            rowKey={(i) => i.id}
          />
        ) : filtersActive ? (
          <Empty>
            <p>No incidents match the current filter.</p>
            <Button onClick={() => setFilters(NO_FILTERS)} className="mt-3">
              Clear filters
            </Button>
          </Empty>
        ) : (
          <Empty>No incidents yet. New reports appear here as soon as they are triaged.</Empty>
        )}
      </Panel>

      <ErrorBoundary name="Zone map">
        <FacilityMap
          gazetteer={gazQuery.data}
          gazetteerFailed={gazQuery.isError}
          incidents={filtered}
          onSelectIncident={setSelectedId}
        />
      </ErrorBoundary>

      {selectedId ? (
        <IncidentDrawer
          key={selectedId}
          incidentId={selectedId}
          role={role}
          incidents={incidents}
          escalations={snapshot?.escalations}
          onClose={() => setSelectedId(null)}
          onMutated={() => void onRefresh()}
        />
      ) : null}
    </div>
  );
}
