import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { describe, expect, it } from "vitest";
import {
  canControlDispatch,
  canManageBreach,
  canManageDSR,
  canManageFollowUps,
  canRevealPhone,
  canViewBreaches,
  canViewDSRs,
  canViewFollowUps,
  canViewOpsSecurity,
  canViewRevealLog,
  canViewStudyReports,
} from "./auth";
import {
  currentUgandaFY,
  formatCountdown,
  formatElapsed,
  formatSeconds,
  formatUGX,
  severityMeta,
} from "./format";

describe("format helpers", () => {
  it("computes Uganda July-June fiscal year in EAT", () => {
    expect(currentUgandaFY(new Date("2026-06-30T20:59:59Z"))).toBe("FY2025/26");
    expect(currentUgandaFY(new Date("2026-06-30T21:00:00Z"))).toBe("FY2026/27");
    expect(currentUgandaFY(new Date("2026-12-20T03:00:00Z"))).toBe("FY2026/27");
  });

  it("formats elapsed times and statutory countdowns", () => {
    const start = timestampFromDate(new Date("2026-12-20T00:00:00Z"));
    expect(formatElapsed(start, new Date("2026-12-20T00:00:45Z").getTime())).toBe("45s");
    expect(formatElapsed(start, new Date("2026-12-20T00:05:12Z").getTime())).toBe("5m 12s");

    const due = timestampFromDate(new Date("2026-12-22T00:00:00Z"));
    expect(formatCountdown(due, new Date("2026-12-20T00:00:00Z").getTime())).toEqual({
      label: "2d 0h left",
      overdue: false,
    });
    expect(formatCountdown(due, new Date("2026-12-22T02:30:00Z").getTime())).toEqual({
      label: "-2h 30m overdue",
      overdue: true,
    });
  });

  it("formats UGX, intervals, and non-color-alone severity markers", () => {
    expect(formatUGX(125000n)).toContain("125,000");
    expect(formatSeconds(0)).toBe("—");
    expect(formatSeconds(42.34)).toBe("42.3s");
    expect(formatSeconds(119.5)).toBe("2m 0s");
    expect(formatSeconds(125)).toBe("2m 5s");
    expect(severityMeta("red").markerShape).toBe("diamond");
    expect(severityMeta("yellow").markerShape).toBe("triangle");
    expect(severityMeta("green").markerShape).toBe("circle");
  });
});

describe("RBAC matrix parity", () => {
  it("restricts phone reveal to coordinator and dpo", () => {
    expect(canRevealPhone("coordinator")).toBe(true);
    expect(canRevealPhone("dpo")).toBe(true);
    expect(canRevealPhone("pi")).toBe(false);
    expect(canRevealPhone("medical_director")).toBe(false);
    expect(canRevealPhone("readonly_observer")).toBe(false);
  });

  it("hides reveal log and write controls from readonly_observer", () => {
    expect(canViewRevealLog("readonly_observer")).toBe(false);
    expect(canControlDispatch("readonly_observer")).toBe(false);
    expect(canManageFollowUps("readonly_observer")).toBe(false);
    expect(canManageDSR("readonly_observer")).toBe(false);
    expect(canManageBreach("readonly_observer")).toBe(false);
    expect(canManageDSR("dpo")).toBe(true);
    expect(canManageFollowUps("pi")).toBe(true);
  });

  it("hides follow-up, DSR, and breach queues from roles that cannot list them", () => {
    expect(canViewFollowUps("readonly_observer")).toBe(false);
    expect(canViewDSRs("readonly_observer")).toBe(false);
    expect(canViewBreaches("readonly_observer")).toBe(false);
    expect(canViewBreaches("pi")).toBe(false);
    expect(canViewFollowUps("dpo")).toBe(true);
    expect(canViewDSRs("pi")).toBe(true);
    expect(canViewBreaches("medical_director")).toBe(true);
  });

  it("hides study analytics and ops security counters from readonly_observer", () => {
    expect(canViewStudyReports("readonly_observer")).toBe(false);
    expect(canViewOpsSecurity("readonly_observer")).toBe(false);
    expect(canViewStudyReports("pi")).toBe(true);
    expect(canViewOpsSecurity("dpo")).toBe(true);
  });
});
