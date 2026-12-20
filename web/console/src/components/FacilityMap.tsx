import { useEffect, useMemo, useRef, useState } from "react";
import type { GetGazetteerResponse, IncidentSummary } from "../gen/sauti/v1/console_pb";
import { severityMeta } from "../lib/format";

interface FacilityMapProps {
  gazetteer: GetGazetteerResponse | undefined;
  incidents: IncidentSummary[];
  onSelectIncident: (id: string) => void;
}

const PMTILES_URL = import.meta.env.VITE_PMTILES_URL;

function supportsWebGL2(): boolean {
  try {
    const canvas = document.createElement("canvas");
    return Boolean(canvas.getContext("webgl2"));
  } catch {
    return false;
  }
}

export function FacilityMap({ gazetteer, incidents, onSelectIncident }: FacilityMapProps) {
  const [mapMode, setMapMode] = useState<"schematic" | "pmtiles">(() =>
    PMTILES_URL && supportsWebGL2() ? "pmtiles" : "schematic",
  );
  const [fallbackNote, setFallbackNote] = useState(false);
  const mapContainerRef = useRef<HTMLDivElement | null>(null);
  const initialCenterRef = useRef<[number, number]>(
    gazetteer?.facilities[0]
      ? [gazetteer.facilities[0].lon, gazetteer.facilities[0].lat]
      : [32.5825, 0.3476],
  );

  useEffect(() => {
    if (mapMode !== "pmtiles" || !PMTILES_URL || !mapContainerRef.current) return;
    let disposed = false;
    let cleanup = () => {};

    const boot = async () => {
      try {
        const [maplibregl, { Protocol }] = await Promise.all([
          import("maplibre-gl"),
          import("pmtiles"),
        ]);
        if (disposed || !mapContainerRef.current) return;
        const protocol = new Protocol();
        maplibregl.addProtocol("pmtiles", protocol.tile);

        const map = new maplibregl.Map({
          container: mapContainerRef.current,
          center: initialCenterRef.current,
          zoom: 12,
          attributionControl: { compact: true },
          style: {
            version: 8,
            sources: {
              basemap: {
                type: "vector",
                url: `pmtiles://${PMTILES_URL}`,
              },
            },
            layers: [
              {
                id: "bg",
                type: "background",
                paint: { "background-color": "#f8faf9" },
              },
            ],
          },
        });
        cleanup = () => {
          map.remove();
          maplibregl.removeProtocol("pmtiles");
        };
      } catch {
        if (!disposed) {
          setFallbackNote(true);
          setMapMode("schematic");
        }
      }
    };

    void boot();
    return () => {
      disposed = true;
      cleanup();
    };
  }, [mapMode]);

  const bounds = useMemo(() => {
    const cols: number[] = [];
    const rows: number[] = [];
    for (const w of gazetteer?.wards ?? []) {
      cols.push(w.centreCol);
      rows.push(w.centreRow);
    }
    for (const f of gazetteer?.facilities ?? []) {
      cols.push(f.zoneCol);
      rows.push(f.zoneRow);
    }
    for (const inc of incidents) {
      if (inc.hasZone) {
        cols.push(inc.zoneCol);
        rows.push(inc.zoneRow);
      }
    }
    if (cols.length === 0 || rows.length === 0) {
      return { minCol: 0, maxCol: 10, minRow: 0, maxRow: 10 };
    }
    const rawMinCol = Math.min(...cols);
    const rawMaxCol = Math.max(...cols);
    const rawMinRow = Math.min(...rows);
    const rawMaxRow = Math.max(...rows);
    const padCol = Math.max(1, Math.ceil((rawMaxCol - rawMinCol) * 0.35));
    const padRow = Math.max(1, Math.ceil((rawMaxRow - rawMinRow) * 0.35));
    return {
      minCol: rawMinCol - padCol,
      maxCol: rawMaxCol + padCol,
      minRow: rawMinRow - padRow,
      maxRow: rawMaxRow + padRow,
    };
  }, [gazetteer, incidents]);

  const width = 420;
  const height = 300;
  const pad = 34;
  const colSpan = Math.max(1, bounds.maxCol - bounds.minCol);
  const rowSpan = Math.max(1, bounds.maxRow - bounds.minRow);
  const toX = (col: number) => pad + ((col - bounds.minCol) / colSpan) * (width - pad * 2);
  const toY = (row: number) =>
    height - pad - ((row - bounds.minRow) / rowSpan) * (height - pad * 2);

  const zonedIncidents = incidents.filter((i) => i.hasZone);

  return (
    <section
      aria-label="Operational zone map"
      className="rounded-xl border border-line bg-panel p-4"
    >
      <div className="flex items-center justify-between gap-2 pb-3">
        <div>
          <h2 className="text-sm font-bold text-ink">Zone &amp; facility map</h2>
          <p className="text-xs text-muted">
            {gazetteer
              ? `Gazetteer ${gazetteer.version} (${gazetteer.status})`
              : "Loading gazetteer"}
          </p>
        </div>
        <span className="rounded-full border border-line bg-canvas px-2.5 py-0.5 text-[11px] font-semibold text-muted">
          {mapMode === "pmtiles"
            ? "MapLibre + PMTiles"
            : fallbackNote
              ? "500 m Grid (PMTiles fallback)"
              : "500 m Grid View"}
        </span>
      </div>

      {mapMode === "pmtiles" ? (
        <div
          ref={mapContainerRef}
          className="h-[300px] w-full overflow-hidden rounded-lg border border-line"
        />
      ) : (
        <div className="overflow-hidden rounded-lg border border-line bg-[#f8faf9]">
          <svg
            viewBox={`0 0 ${width} ${height}`}
            role="img"
            aria-label={`Operational grid showing ${gazetteer?.wards.length ?? 0} wards, ${gazetteer?.facilities.length ?? 0} facilities, and ${zonedIncidents.length} zoned incidents`}
            className="block h-[300px] w-full"
          >
            {[0, 1, 2, 3, 4, 5].map((step) => {
              const x = pad + (step / 5) * (width - pad * 2);
              const y = pad + (step / 5) * (height - pad * 2);
              return (
                <g key={`grid-${step}`}>
                  <line x1={x} y1={pad} x2={x} y2={height - pad} stroke="#e3e0d9" strokeWidth="1" />
                  <line x1={pad} y1={y} x2={width - pad} y2={y} stroke="#e3e0d9" strokeWidth="1" />
                </g>
              );
            })}

            {(gazetteer?.wards ?? []).map((w, idx) => {
              const fills = ["#e3efe6", "#e6edf7", "#f4eedf", "#eee9f5"];
              const cx = toX(w.centreCol);
              const cy = toY(w.centreRow);
              return (
                <g key={w.id}>
                  <circle
                    cx={cx}
                    cy={cy}
                    r={26}
                    fill={fills[idx % fills.length]}
                    stroke="#c9c5bc"
                  />
                  <text
                    x={cx}
                    y={idx === 1 ? cy - 31 : cy + 36}
                    textAnchor="middle"
                    fontSize="10"
                    fill="#57534d"
                    fontWeight="600"
                    stroke="#f8faf9"
                    strokeWidth="3"
                    paintOrder="stroke"
                  >
                    {w.nameEn}
                  </text>
                </g>
              );
            })}

            {(gazetteer?.facilities ?? []).map((f) => {
              const x = toX(f.zoneCol);
              const y = toY(f.zoneRow);
              return (
                <g key={f.id}>
                  <rect
                    x={x - 7}
                    y={y - 7}
                    width={14}
                    height={14}
                    rx={3}
                    fill={f.forwardingEnabled ? "#100d10" : "#57534d"}
                    stroke="#ffffff"
                    strokeWidth="2"
                  />
                  <text
                    x={x > width - 120 ? x - 11 : x + 11}
                    y={y + 4}
                    textAnchor={x > width - 120 ? "end" : "start"}
                    fontSize="10"
                    fill="#100d10"
                    fontWeight="700"
                    stroke="#f8faf9"
                    strokeWidth="3"
                    paintOrder="stroke"
                  >
                    {f.nameEn}
                  </text>
                </g>
              );
            })}

            {zonedIncidents.map((inc) => {
              const meta = severityMeta(inc.severity);
              const x = toX(inc.zoneCol);
              const y = toY(inc.zoneRow);
              return (
                <g key={inc.id}>
                  {meta.markerShape === "diamond" ? (
                    <polygon
                      points={`${x},${y - 9} ${x + 9},${y} ${x},${y + 9} ${x - 9},${y}`}
                      fill={meta.markerFill}
                      stroke="#ffffff"
                      strokeWidth="2"
                    />
                  ) : meta.markerShape === "triangle" ? (
                    <polygon
                      points={`${x},${y - 9} ${x + 9},${y + 8} ${x - 9},${y + 8}`}
                      fill={meta.markerFill}
                      stroke="#ffffff"
                      strokeWidth="2"
                    />
                  ) : (
                    <circle
                      cx={x}
                      cy={y}
                      r={7}
                      fill={meta.markerFill}
                      stroke="#ffffff"
                      strokeWidth="2"
                    />
                  )}
                </g>
              );
            })}
          </svg>
        </div>
      )}

      <div className="mt-3 flex flex-wrap items-center justify-between gap-2 text-xs text-muted">
        <div className="flex flex-wrap items-center gap-3">
          <span className="inline-flex items-center gap-1">
            <span className="inline-block h-2.5 w-2.5 rotate-45 bg-t-red" aria-hidden="true" />
            Red
          </span>
          <span className="inline-flex items-center gap-1">
            <span
              className="inline-block h-0 w-0 border-x-[5px] border-b-[9px] border-x-transparent border-b-t-yellow"
              aria-hidden="true"
            />
            Yellow
          </span>
          <span className="inline-flex items-center gap-1">
            <span className="inline-block h-2.5 w-2.5 rounded-full bg-t-green" aria-hidden="true" />
            Green
          </span>
          <span className="inline-flex items-center gap-1">
            <span className="inline-block h-2.5 w-2.5 rounded-[2px] bg-brand" aria-hidden="true" />
            Facility
          </span>
        </div>
        <span className="tabular-nums">{zonedIncidents.length} mapped</span>
      </div>

      {zonedIncidents.length > 0 ? (
        <div className="mt-3 flex flex-wrap gap-1.5 border-t border-line pt-3">
          {zonedIncidents.slice(0, 6).map((inc) => (
            <button
              key={inc.id}
              type="button"
              onClick={() => onSelectIncident(inc.id)}
              className="rounded-md border border-line bg-canvas px-2 py-1 text-xs font-semibold text-ink hover:border-brand tabular-nums"
            >
              {inc.reference}
            </button>
          ))}
        </div>
      ) : null}
    </section>
  );
}
