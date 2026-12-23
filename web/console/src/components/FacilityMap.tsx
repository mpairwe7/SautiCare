import type { GeoJSONSource, Map as MapLibreMap } from "maplibre-gl";
import { useEffect, useMemo, useRef, useState } from "react";
import type { GetGazetteerResponse, IncidentSummary } from "../gen/sauti/v1/console_pb";
import { severityMeta } from "../lib/format";

interface FacilityMapProps {
  gazetteer: GetGazetteerResponse | undefined;
  incidents: IncidentSummary[];
  onSelectIncident: (id: string) => void;
}

const PMTILES_URL = import.meta.env.VITE_PMTILES_URL;
const PMTILES_STYLE_URL = import.meta.env.VITE_PMTILES_STYLE_URL;

const WGS84_A = 6378137.0;
const WGS84_F = 1 / 298.257223563;
const WGS84_E2 = WGS84_F * (2 - WGS84_F);
const WGS84_EP2 = WGS84_E2 / (1 - WGS84_E2);
const UTM_K0 = 0.9996;
const UTM_FALSE_E = 500000.0;
const UTM_LON0 = (33.0 * Math.PI) / 180;
const GRID_CELL_M = 500.0;
const MAP_VIEW_W = 720;
const MAP_VIEW_H = 420;

function utm36nToLonLat(easting: number, northing: number): [number, number] {
  const x = easting - UTM_FALSE_E;
  const m = northing / UTM_K0;
  const e4 = WGS84_E2 * WGS84_E2;
  const e6 = e4 * WGS84_E2;
  const mu = m / (WGS84_A * (1 - WGS84_E2 / 4 - (3 * e4) / 64 - (5 * e6) / 256));
  const e1 = (1 - Math.sqrt(1 - WGS84_E2)) / (1 + Math.sqrt(1 - WGS84_E2));
  const e12 = e1 * e1;
  const e13 = e12 * e1;
  const e14 = e13 * e1;
  const phi1 =
    mu +
    ((3 * e1) / 2 - (27 * e13) / 32) * Math.sin(2 * mu) +
    ((21 * e12) / 16 - (55 * e14) / 32) * Math.sin(4 * mu) +
    ((151 * e13) / 96) * Math.sin(6 * mu) +
    ((1097 * e14) / 512) * Math.sin(8 * mu);
  const sin1 = Math.sin(phi1);
  const cos1 = Math.cos(phi1);
  const tan1 = Math.tan(phi1);
  const n1 = WGS84_A / Math.sqrt(1 - WGS84_E2 * sin1 * sin1);
  const t1 = tan1 * tan1;
  const c1 = WGS84_EP2 * cos1 * cos1;
  const r1 = (WGS84_A * (1 - WGS84_E2)) / (1 - WGS84_E2 * sin1 * sin1) ** 1.5;
  const d = x / (n1 * UTM_K0);
  const d2 = d * d;
  const d3 = d2 * d;
  const d4 = d3 * d;
  const d5 = d4 * d;
  const d6 = d5 * d;
  const lat =
    phi1 -
    ((n1 * tan1) / r1) *
      (d2 / 2 -
        ((5 + 3 * t1 + 10 * c1 - 4 * c1 * c1 - 9 * WGS84_EP2) * d4) / 24 +
        ((61 + 90 * t1 + 298 * c1 + 45 * t1 * t1 - 252 * WGS84_EP2 - 3 * c1 * c1) * d6) / 720);
  const lon =
    UTM_LON0 +
    (d -
      ((1 + 2 * t1 + c1) * d3) / 6 +
      ((5 - 2 * c1 + 28 * t1 - 3 * c1 * c1 + 8 * WGS84_EP2 + 24 * t1 * t1) * d5) / 120) /
      cos1;
  return [(lon * 180) / Math.PI, (lat * 180) / Math.PI];
}

function markerIconId(shape: "diamond" | "triangle" | "circle" | "square", fill: string) {
  return `sauti-${shape}-${fill}`;
}

function createMarkerImage(
  shape: "diamond" | "triangle" | "circle" | "square",
  fill: string,
): { width: number; height: number; data: Uint8ClampedArray } {
  const size = 24;
  const canvas = document.createElement("canvas");
  canvas.width = size;
  canvas.height = size;
  const ctx = canvas.getContext("2d");
  if (!ctx) {
    return { width: size, height: size, data: new Uint8ClampedArray(size * size * 4) };
  }
  ctx.beginPath();
  if (shape === "diamond") {
    ctx.moveTo(12, 2);
    ctx.lineTo(22, 12);
    ctx.lineTo(12, 22);
    ctx.lineTo(2, 12);
    ctx.closePath();
  } else if (shape === "triangle") {
    ctx.moveTo(12, 2);
    ctx.lineTo(22, 20);
    ctx.lineTo(2, 20);
    ctx.closePath();
  } else if (shape === "square") {
    ctx.roundRect(4, 4, 16, 16, 3);
  } else {
    ctx.arc(12, 12, 8, 0, Math.PI * 2);
  }
  ctx.fillStyle = fill;
  ctx.fill();
  ctx.strokeStyle = "#ffffff";
  ctx.lineWidth = 2.5;
  ctx.stroke();
  return { width: size, height: size, data: ctx.getImageData(0, 0, size, size).data };
}

function buildFacilitiesFC(gazetteer: GetGazetteerResponse | undefined) {
  return {
    type: "FeatureCollection" as const,
    features: (gazetteer?.facilities ?? []).map((f) => ({
      type: "Feature" as const,
      geometry: { type: "Point" as const, coordinates: [f.lon, f.lat] },
      properties: {
        id: f.id,
        name: f.nameEn,
        icon: f.forwardingEnabled ? "sauti-facility-on" : "sauti-facility-off",
      },
    })),
  };
}

function buildIncidentsFC(incidents: IncidentSummary[]) {
  return {
    type: "FeatureCollection" as const,
    features: incidents
      .filter((inc) => inc.hasZone)
      .map((inc) => {
        const meta = severityMeta(inc.severity);
        return {
          type: "Feature" as const,
          geometry: {
            type: "Point" as const,
            coordinates: utm36nToLonLat(
              (inc.zoneCol + 0.5) * GRID_CELL_M,
              (inc.zoneRow + 0.5) * GRID_CELL_M,
            ),
          },
          properties: {
            id: inc.id,
            reference: inc.reference,
            shape: meta.markerShape,
            color: meta.markerFill,
            icon: markerIconId(meta.markerShape, meta.markerFill),
          },
        };
      }),
  };
}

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
    PMTILES_URL && PMTILES_STYLE_URL && supportsWebGL2() ? "pmtiles" : "schematic",
  );
  const [fallbackNote, setFallbackNote] = useState(false);
  const mapContainerRef = useRef<HTMLDivElement | null>(null);
  const mapRef = useRef<MapLibreMap | null>(null);
  const loadedRef = useRef(false);
  const gazetteerRef = useRef(gazetteer);
  const incidentsRef = useRef(incidents);
  const onSelectIncidentRef = useRef(onSelectIncident);
  gazetteerRef.current = gazetteer;
  incidentsRef.current = incidents;
  onSelectIncidentRef.current = onSelectIncident;

  const initialCenterRef = useRef<[number, number]>(
    gazetteer?.facilities[0]
      ? [gazetteer.facilities[0].lon, gazetteer.facilities[0].lat]
      : [32.5825, 0.3476],
  );

  useEffect(() => {
    if (mapMode !== "pmtiles" || !PMTILES_URL || !PMTILES_STYLE_URL || !mapContainerRef.current) {
      return;
    }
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
          style: PMTILES_STYLE_URL,
        });
        mapRef.current = map;

        map.on("error", () => {
          if (!disposed && !loadedRef.current) {
            setFallbackNote(true);
            setMapMode("schematic");
          }
        });

        map.on("load", () => {
          if (disposed) return;
          loadedRef.current = true;
          map.addImage("sauti-facility-on", createMarkerImage("square", "#100d10"));
          map.addImage("sauti-facility-off", createMarkerImage("square", "#57534d"));
          for (const sev of ["red", "yellow", "green", "pending"] as const) {
            const meta = severityMeta(sev);
            map.addImage(
              markerIconId(meta.markerShape, meta.markerFill),
              createMarkerImage(meta.markerShape, meta.markerFill),
            );
          }
          map.addSource("sauti-facilities", {
            type: "geojson",
            data: buildFacilitiesFC(gazetteerRef.current),
          });
          map.addSource("sauti-incidents", {
            type: "geojson",
            data: buildIncidentsFC(incidentsRef.current),
          });
          map.addLayer({
            id: "sauti-facilities-layer",
            type: "symbol",
            source: "sauti-facilities",
            layout: {
              "icon-image": ["get", "icon"],
              "icon-allow-overlap": true,
              "icon-ignore-placement": true,
            },
          });
          map.addLayer({
            id: "sauti-incidents-layer",
            type: "symbol",
            source: "sauti-incidents",
            layout: {
              "icon-image": ["get", "icon"],
              "icon-allow-overlap": true,
              "icon-ignore-placement": true,
            },
          });
          map.on("click", "sauti-incidents-layer", (ev) => {
            const props = ev.features?.[0]?.properties;
            const id = props ? Object.getOwnPropertyDescriptor(props, "id")?.value : undefined;
            if (typeof id === "string" && id) onSelectIncidentRef.current(id);
          });
        });

        cleanup = () => {
          loadedRef.current = false;
          mapRef.current = null;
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

  useEffect(() => {
    const map = mapRef.current;
    if (!map || !loadedRef.current) return;
    const facSrc = map.getSource("sauti-facilities") as GeoJSONSource | undefined;
    if (facSrc) facSrc.setData(buildFacilitiesFC(gazetteer));
    const incSrc = map.getSource("sauti-incidents") as GeoJSONSource | undefined;
    if (incSrc) incSrc.setData(buildIncidentsFC(incidents));
  }, [gazetteer, incidents]);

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

  const width = MAP_VIEW_W;
  const height = MAP_VIEW_H;
  const pad = 36;
  const colSpan = Math.max(1, bounds.maxCol - bounds.minCol);
  const rowSpan = Math.max(1, bounds.maxRow - bounds.minRow);
  const toX = (col: number) => pad + ((col - bounds.minCol) / colSpan) * (width - pad * 2);
  const toY = (row: number) =>
    height - pad - ((row - bounds.minRow) / rowSpan) * (height - pad * 2);

  const zonedIncidents = incidents.filter((i) => i.hasZone);

  return (
    <section
      aria-label="Operational zone map"
      className="console-card min-w-0 rounded-xl border border-line bg-panel"
    >
      <div className="flex flex-wrap items-center justify-between gap-2 pb-3">
        <div className="min-w-0">
          <h2 className="text-lg font-bold text-ink">Zone &amp; facility map</h2>
          <p className="text-base text-muted">
            {!gazetteer
              ? "Loading gazetteer"
              : gazetteer.version
                ? gazetteer.status
                  ? `Gazetteer ${gazetteer.version} (${gazetteer.status})`
                  : `Gazetteer ${gazetteer.version}`
                : "No gazetteer loaded"}
          </p>
        </div>
        <span className="rounded-full border border-line bg-canvas px-2.5 py-1 text-sm font-semibold text-muted">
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
          className="h-[420px] w-full overflow-hidden rounded-lg border border-line"
        />
      ) : gazetteer && !gazetteer.version ? (
        <p className="flex h-[420px] items-center justify-center rounded-lg border border-line bg-[#f8faf9] px-4 text-center text-base text-muted">
          No gazetteer loaded. Ward and facility layers appear after a gazetteer is published.
        </p>
      ) : (
        <div className="overflow-hidden rounded-lg border border-line bg-[#f8faf9]">
          <svg
            viewBox={`0 0 ${width} ${height}`}
            role="img"
            aria-label={`Operational grid showing ${gazetteer?.wards.length ?? 0} wards, ${gazetteer?.facilities.length ?? 0} facilities, and ${zonedIncidents.length} zoned incidents. Ward and facility names are listed below the map.`}
            className="block h-[420px] w-full"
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
                <circle
                  key={w.id}
                  cx={cx}
                  cy={cy}
                  r={26}
                  fill={fills[idx % fills.length]}
                  stroke="#c9c5bc"
                />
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

      {gazetteer && (gazetteer.wards.length > 0 || gazetteer.facilities.length > 0) ? (
        <div className="mt-3 border-t border-line pt-3">
          <h3 className="text-base font-bold text-ink">Wards and facilities</h3>
          <ul className="mt-2 grid grid-cols-1 gap-1 text-base text-ink min-[24.375rem]:grid-cols-2">
            {gazetteer.wards.map((w) => (
              <li key={`ward-${w.id}`}>
                <span className="font-semibold text-muted">Ward</span> {w.nameEn}
              </li>
            ))}
            {gazetteer.facilities.map((f) => (
              <li key={`facility-${f.id}`}>
                <span className="font-semibold text-muted">Facility</span> {f.nameEn}
              </li>
            ))}
          </ul>
        </div>
      ) : null}

      <div className="mt-3 flex flex-wrap items-center justify-between gap-2 text-base text-muted">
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
              className="rounded-md border border-line bg-canvas px-3 py-2 text-base font-semibold text-ink hover:border-brand tabular-nums"
            >
              {inc.reference}
            </button>
          ))}
        </div>
      ) : null}
    </section>
  );
}
