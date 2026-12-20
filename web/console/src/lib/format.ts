import type { Timestamp } from "@bufbuild/protobuf/wkt";

const EAT_FORMATTER = new Intl.DateTimeFormat("en-UG", {
  timeZone: "Africa/Kampala",
  year: "numeric",
  month: "short",
  day: "2-digit",
  hour: "2-digit",
  minute: "2-digit",
  second: "2-digit",
  hour12: false,
});

const EAT_DATE_FORMATTER = new Intl.DateTimeFormat("en-UG", {
  timeZone: "Africa/Kampala",
  year: "numeric",
  month: "short",
  day: "2-digit",
});

const UGX_FORMATTER = new Intl.NumberFormat("en-UG", {
  maximumFractionDigits: 0,
});

export function tsToDate(ts: Timestamp | undefined): Date | null {
  if (!ts) return null;
  const ms = Number(ts.seconds) * 1000 + Math.floor(ts.nanos / 1_000_000);
  if (!Number.isFinite(ms) || ms <= 0) return null;
  return new Date(ms);
}

export function formatEAT(ts: Timestamp | undefined): string {
  const d = tsToDate(ts);
  if (!d) return "—";
  return `${EAT_FORMATTER.format(d)} EAT`;
}

export function formatEATDate(ts: Timestamp | undefined): string {
  const d = tsToDate(ts);
  if (!d) return "—";
  return EAT_DATE_FORMATTER.format(d);
}

export function formatElapsed(from: Timestamp | undefined, nowMs: number): string {
  const d = tsToDate(from);
  if (!d) return "—";
  const sec = Math.max(0, Math.floor((nowMs - d.getTime()) / 1000));
  if (sec < 60) return `${sec}s`;
  const min = Math.floor(sec / 60);
  if (min < 60) return `${min}m ${sec % 60}s`;
  const hr = Math.floor(min / 60);
  return `${hr}h ${min % 60}m`;
}

export function formatCountdown(
  target: Timestamp | undefined,
  nowMs: number,
): {
  label: string;
  overdue: boolean;
} {
  const d = tsToDate(target);
  if (!d) return { label: "—", overdue: false };
  const diffSec = Math.floor((d.getTime() - nowMs) / 1000);
  const overdue = diffSec < 0;
  const abs = Math.abs(diffSec);
  const days = Math.floor(abs / 86400);
  const hrs = Math.floor((abs % 86400) / 3600);
  const mins = Math.floor((abs % 3600) / 60);
  const text = days > 0 ? `${days}d ${hrs}h` : hrs > 0 ? `${hrs}h ${mins}m` : `${mins}m`;
  return { label: overdue ? `-${text} overdue` : `${text} left`, overdue };
}

export function formatUGX(amount: bigint | number): string {
  return `UGX ${UGX_FORMATTER.format(typeof amount === "bigint" ? Number(amount) : amount)}`;
}

export function formatSeconds(sec: number): string {
  if (!Number.isFinite(sec) || sec <= 0) return "—";
  if (sec < 60) return `${sec.toFixed(1)}s`;
  const min = Math.floor(sec / 60);
  const rem = Math.round(sec % 60);
  return `${min}m ${rem}s`;
}

export function currentUgandaFY(now = new Date()): string {
  const eatMs = now.getTime() + 3 * 3600 * 1000;
  const eat = new Date(eatMs);
  let start = eat.getUTCFullYear();
  if (eat.getUTCMonth() < 6) start -= 1;
  const end = String((start + 1) % 100).padStart(2, "0");
  return `FY${start}/${end}`;
}

export function severityMeta(sev: string): {
  label: string;
  className: string;
  markerFill: string;
  markerShape: "diamond" | "triangle" | "circle" | "square";
} {
  switch (sev) {
    case "red":
      return {
        label: "RED",
        className: "bg-red-tint text-t-red border-t-red/30",
        markerFill: "#b42318",
        markerShape: "diamond",
      };
    case "yellow":
      return {
        label: "YELLOW",
        className: "bg-amber-tint text-t-yellow border-t-yellow/30",
        markerFill: "#8a5300",
        markerShape: "triangle",
      };
    case "green":
      return {
        label: "GREEN",
        className: "bg-green-tint text-t-green border-t-green/30",
        markerFill: "#067647",
        markerShape: "circle",
      };
    default:
      return {
        label: sev ? sev.toUpperCase() : "PENDING",
        className: "bg-blue-tint text-t-pending border-t-pending/30",
        markerFill: "#1f5fb0",
        markerShape: "square",
      };
  }
}

export function downloadTextFile(filename: string, content: string, mime: string): void {
  const blob = new Blob([content], { type: mime });
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = filename;
  document.body.appendChild(a);
  a.click();
  a.remove();
  URL.revokeObjectURL(url);
}
