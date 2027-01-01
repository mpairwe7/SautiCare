// Synthetic console-api for UI checks: serves dist/ under the production CSP and
// answers the ConsoleService RPCs from schema-checked fixtures. No database, no
// real data. The scenario comes from the `mock_scenario` cookie, or from MOCK_SCENARIO.
import { readFile } from "node:fs/promises";
import { createServer, type IncomingMessage, type ServerResponse } from "node:http";
import { extname, join, normalize } from "node:path";
import { fileURLToPath } from "node:url";
import { create, type DescMessage, type MessageInitShape, toJson } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import * as pb from "../../src/gen/sauti/v1/console_pb.ts";

const PORT = Number(process.env["MOCK_PORT"] ?? 4179);
const DIST = process.env["MOCK_DIST"] ?? fileURLToPath(new URL("../../dist", import.meta.url));
const MIN = 60_000;
const HOUR = 60 * MIN;
const DAY = 24 * HOUR;

// Mirrors buildCSP in internal/platform/consoleapi/security.go.
const CSP = [
  "default-src 'self'",
  "script-src 'self'",
  "style-src 'self'",
  "img-src 'self' data: blob:",
  "font-src 'self'",
  "connect-src 'self'",
  "worker-src 'self' blob:",
  "object-src 'none'",
  "frame-ancestors 'none'",
  "base-uri 'none'",
  "form-action 'self'",
  "report-uri /api/v1/csp-report",
].join("; ");

type Scenario = "busy" | "empty" | "down" | "expiring" | "suspended" | "ems_lost" | "ems_late";

/** In `ems_late`, how long after the first board of a sign-in Sauti gives up on a call to 912. */
const LATE_MS = 15_000;

const ago = (ms: number) => timestampFromMs(Date.now() - ms);
const ahead = (ms: number) => timestampFromMs(Date.now() + ms);
const uuid = (n: number) => `01930000-0000-7000-8000-${String(n).padStart(12, "0")}`;

/** This case has ended, so the board does not list it and only a search finds it. */
const CLOSED = { n: 78, reference: "178-204-7783" };

/** As internal/incident/damm.go: the server refuses a reference whose last digit does not fit. */
const DAMM = [
  "0317598642",
  "7092154863",
  "4206871359",
  "1750983426",
  "6123045978",
  "3674209581",
  "5869720134",
  "8945362017",
  "9438617205",
  "2581436790",
];
const isReference = (digits: string) =>
  /^\d{10}$/.test(digits) &&
  [...digits].reduce((row, digit) => DAMM[Number(row)]?.[Number(digit)] ?? "", "0") === "0";

const WARDS = ["Bwaise I", "Bwaise II", "Kawempe I", "Kazo-Angola", "Makerere III", "Mulago II"];
const STATES = ["triaged", "dispatching", "assigned", "on_scene", "transporting"];
const CATEGORIES = ["obstetric", "trauma", "acute_medical", "poisoning", "other"];
const SEVERITIES = ["red", "yellow", "green", "red", "yellow", ""];

function incident(n: number): MessageInitShape<typeof pb.IncidentSummarySchema> {
  return {
    id: uuid(n),
    reference: `${100 + n}-204-${7710 + n}`,
    channel: n % 2 ? "ussd_at" : "ivr",
    state: STATES[n % STATES.length] ?? "assigned",
    version: BigInt(n + 3),
    severity: SEVERITIES[n % SEVERITIES.length] ?? "",
    category: CATEGORIES[n % CATEGORIES.length] ?? "",
    ageBand: n % 3 ? "age_18_59" : "under_5",
    ward: WARDS[n % WARDS.length] ?? "",
    landmark:
      n === 1
        ? "Opposite the old Kawempe Mbogo Muslim Secondary School borehole, behind the welding yard"
        : "Near the main market gate",
    hasZone: n % 4 !== 3,
    zoneCol: 904 + (n % 6),
    zoneRow: 76 + (n % 5),
    locationQuality: "landmark",
    escalated: n < 2,
    absorbedCount: n === 0 ? 2 : 0,
    t1: ago((n * 7 + 3) * MIN),
    ...(n % 5 === 0 ? {} : { t2: ago((n * 7 + 2) * MIN) }),
    ...(EMS[n] ? { ems: EMS[n] } : {}),
  };
}

/** What Sauti has recorded about 912, on some of the red incidents. */
const EMS: Record<number, MessageInitShape<typeof pb.EMSRecordSchema>> = {
  0: { deskCalls: 3, deskLastCallAt: ago(6 * MIN), deskUnansweredAt: ago(3 * MIN) },
  3: { deskCalls: 1, deskConfirmedAt: ago(20 * MIN), ambulanceAskedAt: ago(8 * MIN) },
  6: { deskCalls: 1, deskLastCallAt: ago(MIN) },
  9: { deskUnansweredAt: ago(60 * MIN), ambulanceAskedAt: ago(5 * MIN) },
};
const REQUEST = "01930000-0000-7000-8000-0000000000a1";

function emsLink(s: Scenario): MessageInitShape<typeof pb.GetEMSLinkResponseSchema> {
  if (s === "empty") return {};
  const lost = s === "ems_lost";
  return {
    deskCallsOn: true,
    configured: true,
    reachable: !lost,
    readAt: ago(lost ? 4 * MIN : 0),
    keptSince: ago(3 * HOUR),
    lastContactAt: ago(lost ? 4 * MIN : 3_000),
    feedReadAt: ago(lost ? 4 * MIN : 1_000),
    withheld: 1,
    incidents: [
      { reference: "100-204-7710" },
      {
        reference: "103-204-7713",
        requestId: REQUEST,
        requestedAt: ago(8 * MIN),
        received: true,
        answered: true,
        answers: [
          { status: "seen", partnerIncidentId: "TEST-2026-000417", at: ago(20 * MIN) },
          { status: "accepted", requestId: REQUEST, at: ago(7 * MIN) },
          {
            status: "dispatched",
            unit: "TEST-UNIT-04",
            requestId: REQUEST,
            at: ago(6 * MIN),
            expectedArrivalAt: ahead(9 * MIN),
          },
        ],
      },
      { reference: "106-204-7716", answers: [{ status: "seen", at: ago(MIN) }] },
      {
        reference: "109-204-7719",
        requestId: `${REQUEST.slice(0, -1)}2`,
        requestedAt: ago(5 * MIN),
        received: true,
      },
    ],
  };
}

function snapshot(s: Scenario, openMs: number) {
  const incidents = s === "empty" ? [] : Array.from({ length: 14 }, (_, i) => incident(i));
  const early = s === "ems_late" && openMs < LATE_MS;
  if (s === "ems_late")
    for (const [n, i] of incidents.entries()) if (n > 0 || early) i.ems = undefined;
  return {
    generatedAt: ago(0),
    control:
      s === "suspended"
        ? { suspended: true, reason: "Gateway fault under investigation", changedAt: ago(HOUR) }
        : { suspended: false },
    surge:
      s === "empty" ? { waiting: 0, available: 12 } : { waiting: 6, available: 3, surge: true },
    incidents,
    escalations:
      s === "empty"
        ? []
        : [
            {
              incidentId: uuid(0),
              reference: "100-204-7710",
              severity: "red",
              seq: 9n,
              reasons: ["red_no_acceptance"],
              oldestAt: ago(4 * MIN),
              calls: 2,
            },
            {
              incidentId: uuid(1),
              reference: "101-204-7711",
              severity: "yellow",
              seq: 4n,
              reasons: ["voice_handed_over", "dispatch_stalled"],
              oldestAt: ago(11 * MIN),
              calls: 5,
            },
          ],
    taskCounts:
      s === "empty"
        ? {}
        : {
            unackedEscalations: 2,
            locationCallbacks: 2,
            deskUnanswered: s === "ems_late" ? (early ? 0 : 1) : 2,
            deskWaiting: s === "ems_late" ? 0 : 1,
            followUpsPending: 3,
            dsrsOpen: 2,
            dsrsOverdue: 1,
            breachesOpen: 1,
          },
    tool4Status: "pending",
    totalActiveCount: incidents.length,
  } satisfies MessageInitShape<typeof pb.BoardSnapshotSchema>;
}

const responders = Array.from({ length: 9 }, (_, i) => ({
  id: uuid(500 + i),
  role: i % 3 === 2 ? "transporter" : "vht",
  ward: WARDS[i % WARDS.length] ?? "",
  stage: `Stage ${i + 1}`,
  certifiedAt: ago(200 * DAY),
  certifiedUntil: ahead((i * 40 - 20) * DAY),
  insuredUntil: ahead((i * 30 + 5) * DAY),
  kitOk: i !== 3,
  status: "active",
  skills: i % 2 ? ["first_aid", "basic_obstetric"] : [],
  scopeOfPractice: i % 2 ? "basic_first_aid" : "",
  cadreAffiliation: i % 2 ? "vht" : "",
  eligibleNow: i % 3 !== 0,
  gateFailureReason: i % 3 ? "" : "responder: certification expired",
  onShiftNow: i % 2 === 0,
}));

const options = (labels: string[], values = labels.map((l) => l.toLowerCase())) =>
  labels.map((label, i) => ({ label, value: values[i] ?? "" }));
const AGE_BANDS = ["under_5", "age_18_59", "unknown"];

/** Synthetic questions. The real ones come from config/gated/tool1.yaml. */
const CASE_FORM: MessageInitShape<typeof pb.GetCaseFormResponseSchema> = {
  enabled: true,
  languages: options(["English", "Luganda"], ["en", "lg"]),
  danger: { text: "TEST Any danger sign?", options: options(["Yes", "No", "Unknown"]) },
  category: {
    text: "TEST What happened?",
    options: options(["Injury", "Birth"], ["trauma", "obstetric"]),
  },
  ageBand: {
    text: "TEST Age of the person?",
    options: options(["Under 5", "18 to 59", "Not sure"], AGE_BANDS),
  },
  specificDangers: ["trauma", "obstetric"].flatMap((category) =>
    AGE_BANDS.map((ageBand) => ({
      category,
      ageBand,
      question: { text: `TEST Danger question, ${category}?`, options: options(["Yes", "No"]) },
    })),
  ),
  ward: {
    text: "TEST Which ward?",
    options: options(
      WARDS,
      WARDS.map((_, i) => `w${i}`),
    ),
  },
  places: WARDS.map((name, i) => ({
    ward: `w${i}`,
    question: {
      text: "TEST Nearest place?",
      options: options(
        [`${name} market`, "The other stage", "Other place"],
        [`w${i}_market`, `w${i}_other_stage`, "other"],
      ),
    },
  })),
};

type Handler = (body: Record<string, unknown>, s: Scenario, openMs: number) => unknown;

function reply<D extends DescMessage>(
  schema: D,
  init: (b: Record<string, unknown>, s: Scenario, openMs: number) => MessageInitShape<D>,
): Handler {
  return (body, s, openMs) => toJson(schema, create(schema, init(body, s, openMs)));
}

const interval = (count: number, medianSeconds: number, p90Seconds: number) => ({
  count,
  medianSeconds,
  p90Seconds,
});

const RPC: Record<string, Handler> = {
  GetBoardSnapshot: reply(pb.GetBoardSnapshotResponseSchema, (_b, s, openMs) => ({
    snapshot: snapshot(s, openMs),
  })),
  GetEMSLink: reply(pb.GetEMSLinkResponseSchema, (_b, s) => emsLink(s)),
  GetCaseForm: reply(pb.GetCaseFormResponseSchema, (_b, s) => (s === "empty" ? {} : CASE_FORM)),
  EnterCase: reply(pb.EnterCaseResponseSchema, (b, s) => ({
    incidentId: uuid(3),
    reference: "4839201756",
    severity: b["danger"] === "yes" || b["specificDanger"] === "yes" ? "red" : "green",
    joined: b["landmark"] === "w0_other_stage",
    dispatchSuspended: s === "suspended",
  })),
  GetIncident: reply(pb.GetIncidentResponseSchema, (b) => {
    const n = Number(String(b["incidentId"]).slice(-12));
    return {
      detail: {
        incident: {
          ...incident(n),
          t3: ago(MIN),
          ...(n === CLOSED.n ? { state: "closed", reference: CLOSED.reference } : {}),
        },
        events: [
          {
            seq: 1n,
            type: "incident.opened",
            recordedAt: ago(9 * MIN),
            actorKind: "caller",
            logicVersion: "tool1-placeholder-0.2",
          },
          {
            seq: 2n,
            type: "incident.classified",
            recordedAt: ago(8 * MIN),
            actorKind: "system",
            logicVersion: "tool1-placeholder-0.2",
          },
          {
            seq: 9n,
            type: "incident.escalated",
            recordedAt: ago(4 * MIN),
            actorKind: "system",
            payloadJson: '{"reason":"red_no_acceptance","role":"vht"}',
          },
          ...([5, 77].includes(n)
            ? [
                {
                  seq: 12n,
                  type: "incident.merged",
                  recordedAt: ago(3 * MIN),
                  actorKind: "system",
                  payloadJson: JSON.stringify({ into: uuid(0) }),
                },
              ]
            : []),
          // One merged call is in the loaded queue and one is not.
          ...(n === 0
            ? [5, 77].map((member, i) => ({
                seq: BigInt(10 + i),
                type: "incident.merge_absorbed",
                recordedAt: ago((3 - i) * MIN),
                actorKind: "system",
                payloadJson: JSON.stringify({ from: uuid(member) }),
              }))
            : []),
        ],
        alerts: [
          {
            id: uuid(900),
            responderId: uuid(500),
            role: "vht",
            ring: 1,
            wave: 1,
            outcome: "declined",
            declineReason: "too_far",
          },
          {
            id: uuid(901),
            responderId: uuid(501),
            role: "vht",
            ring: 2,
            wave: 1,
            outcome: "no_response",
          },
        ],
        assignments: [{ role: "vht", responderId: uuid(502), acceptedAt: ago(3 * MIN) }],
        forwards: [
          {
            facilityId: "fac-kawempe-nrh",
            gazetteerVersion: "g1",
            sentAt: ago(4 * MIN),
            timedOutAt: ago(3 * MIN),
            name: "Kawempe National Referral Hospital",
            phone: "+256700000001",
          },
          {
            facilityId: "fac-mulago-nrh",
            gazetteerVersion: "g1",
            sentAt: ago(2 * MIN),
            name: "Mulago National Referral Hospital",
            phone: "+256700000002",
          },
        ],
        callbackNumberGiven: n === 0,
      },
    };
  }),
  FindIncident: reply(pb.FindIncidentResponseSchema, (b) => ({
    incidentId: b["reference"] === CLOSED.reference.replaceAll("-", "") ? uuid(CLOSED.n) : "",
  })),
  AcknowledgeForward: reply(pb.AcknowledgeForwardResponseSchema, () => ({ recorded: true })),
  ListTasks: reply(pb.ListTasksResponseSchema, (_b, s) =>
    s === "empty"
      ? {}
      : {
          locationCallbacks: [
            {
              incidentId: uuid(1),
              reference: "101-204-7711",
              severity: "yellow",
              t1: ago(12 * MIN),
            },
            { incidentId: uuid(3), reference: "103-204-7713", severity: "red", t1: ago(24 * MIN) },
          ],
          followUps: [
            {
              incidentId: uuid(20),
              reference: "120-204-7730",
              consentStatus: "consented",
              status: "queued",
              attemptCount: 1,
            },
            {
              incidentId: uuid(21),
              reference: "121-204-7731",
              consentStatus: "pending",
              status: "awaiting_consent",
              attemptCount: 0,
              lateContact: true,
            },
            {
              incidentId: uuid(22),
              reference: "122-204-7732",
              consentStatus: "guardian_permission",
              status: "completed",
              attemptCount: 3,
            },
          ],
          dsrs: [
            {
              id: uuid(30),
              requestType: "access",
              status: "received",
              subjectRef: "SUBJ-2026-014",
              dueAt: ahead(9 * DAY),
            },
            {
              id: uuid(31),
              requestType: "erasure",
              status: "in_progress",
              subjectRef: "SUBJ-2026-009",
              dueAt: ago(2 * DAY),
              overdue: true,
            },
          ],
          breaches: [
            {
              id: uuid(40),
              summaryCode: "BR-2026-003",
              severity: "high",
              status: "notified_authority",
              dueImmediate: ago(HOUR),
              due24h: ahead(23 * HOUR),
              due48h: ahead(47 * HOUR),
              due72h: ahead(71 * HOUR),
              due7d: ahead(7 * DAY),
              pdpoForm7Ref: "PDPO-F7-2026-03",
              subjectNoticeDirective: "pending_pdpo",
            },
          ],
          expiringResponders: responders.slice(0, 2),
        },
  ),
  GetGazetteer: reply(pb.GetGazetteerResponseSchema, () => ({
    version: "placeholder-0.1",
    status: "placeholder",
    wards: WARDS.map((nameEn, i) => ({
      id: `w${i}`,
      nameEn,
      centreCol: 904 + i,
      centreRow: 76 + ((i * 2) % 5),
    })),
    facilities: [
      {
        id: "f1",
        nameEn: "Kawempe National Referral Hospital",
        lat: 0.379,
        lon: 32.557,
        zoneCol: 905,
        zoneRow: 79,
        forwardingEnabled: true,
      },
      {
        id: "f2",
        nameEn: "Mulago National Referral Hospital",
        lat: 0.338,
        lon: 32.576,
        zoneCol: 908,
        zoneRow: 76,
        forwardingEnabled: false,
      },
    ],
  })),
  ListResponders: reply(pb.ListRespondersResponseSchema, (_b, s) => ({
    responders: s === "empty" ? [] : responders,
  })),
  GetResponderHistory: reply(pb.GetResponderHistoryResponseSchema, () => ({
    items: [
      { alertId: uuid(700), outcome: "no_response", sentAt: ago(DAY) },
      { alertId: uuid(701), outcome: "declined", declineReason: "too_far", sentAt: ago(2 * DAY) },
    ],
  })),
  ListControlLog: reply(pb.ListControlLogResponseSchema, (_b, s) => ({
    entries:
      s === "empty"
        ? []
        : [
            {
              id: "1",
              recordedAt: ago(DAY),
              action: "resumed",
              reason: "Gateway confirmed healthy",
              staffId: uuid(1),
            },
            {
              id: "2",
              recordedAt: ago(DAY + HOUR),
              action: "suspended",
              reason: "Aggregator returned duplicate sessions for eleven minutes",
              staffId: uuid(1),
            },
          ],
  })),
  ListRevealLog: reply(pb.ListRevealLogResponseSchema, (_b, s) => ({
    entries:
      s === "empty"
        ? []
        : [
            {
              id: "1",
              incidentId: uuid(1),
              reference: "101-204-7711",
              staffId: uuid(1),
              reason: "callback",
              revealedAt: ago(HOUR),
            },
          ],
  })),
  RevealCallerPhone: reply(pb.RevealCallerPhoneResponseSchema, (b) => ({
    incidentId: String(b["incidentId"]),
    phoneE164: "+256700000000",
    revealedAt: ago(0),
    ttlSeconds: 60,
  })),
  GetMoHReport: reply(pb.GetMoHReportResponseSchema, () => ({
    fiscalYear: "FY2026/27",
    dhis2Period: "2026July",
    caseloadTotal: 1284,
    ambulanceArrivalPct: 11.4,
    mohSp2BaselinePct: 7,
    mohSp2Target2030Pct: 30,
    knownTransportTotal: 640,
    obstetricIncidents: 412,
    newbornIncidents: 38,
    mergedDuplicateCalls: 57,
    outbreakFlagged: 2,
    observedOnly: true,
    disclaimer:
      "Observed operational counts and server timestamps only; no modelled health impact (Model Card §6). Laboratory analytics. Environment dev. Laboratory: yes. Protocol pending. Production ready: no. Gated flags on: none. Speech assist: off. This is not a production evaluation.",
    callToDispatch: interval(1204, 94, 210),
    dispatchToAlert: interval(1190, 6.2, 14),
    dispatchToAccept: interval(1102, 71, 188),
    dispatchToScene: interval(980, 640, 1410),
    sceneCare: interval(940, 520, 1180),
    sceneToFacility: interval(902, 890, 1720),
    callToFacility: interval(880, 2310, 4020),
  })),
  GetFinancingSummary: reply(pb.GetFinancingSummaryResponseSchema, () => ({
    currency: "UGX",
    callerFeeUgx: 0n,
    disclaimer:
      "Observed operational unit costs only; zero caller fees; no modelled DALY or mortality estimates (Model Card §6). M3 arrival corroboration is pending; RBF verified claim counts are unavailable until arrival-grade and audit-reference evidence are wired. Laboratory analytics. Environment dev. Protocol pending.",
    incidentCount: 1284,
    totalCostUgx: 48_210_500n,
    totalCostUsd: 13_120.4,
    costPerIncidentUgx: 37_547n,
  })),
};

const OPS = {
  observed_only: true,
  modelled_health_impact: false,
  audit_pipeline_separate: true,
  environment: "dev",
  laboratory: true,
  production_ready: false,
  protocol_status: "pending",
  gated_flags_on: [] as string[],
  speech_assist: false,
  console: {
    rpc_requests: 18422,
    rpc_errors: 3,
    http_requests: 20110,
    http_errors: 5,
    active_streams: 4,
    http_inflight: 1,
  },
  security: { auth_failures: 2, rate_limited: 0, phone_reveals: 7 },
};

const MIME: Record<string, string> = {
  ".html": "text/html; charset=utf-8",
  ".js": "text/javascript",
  ".css": "text/css",
  ".woff2": "font/woff2",
  ".svg": "image/svg+xml",
  ".json": "application/json",
  ".txt": "text/plain",
  ".pmtiles": "application/octet-stream",
};

function cookies(req: IncomingMessage): Record<string, string> {
  return Object.fromEntries(
    (req.headers.cookie ?? "").split(";").map((c) => c.trim().split("=") as [string, string]),
  );
}

async function readBody(req: IncomingMessage): Promise<Buffer> {
  const chunks: Buffer[] = [];
  for await (const c of req) chunks.push(c as Buffer);
  return Buffer.concat(chunks);
}

function json(res: ServerResponse, status: number, body: unknown) {
  res.writeHead(status, { "Content-Type": "application/json", "Cache-Control": "no-store" });
  res.end(JSON.stringify(body));
}

function envelope(flags: number, body: unknown): Buffer {
  const data = Buffer.from(JSON.stringify(body));
  const head = Buffer.alloc(5);
  head.writeUInt8(flags, 0);
  head.writeUInt32BE(data.length, 1);
  return Buffer.concat([head, data]);
}

function session(role: string, s: Scenario, extended: boolean) {
  const idle = s === "expiring" && !extended ? 90_000 : 30 * MIN;
  return {
    authenticated: true,
    staff_id: uuid(1),
    role,
    display_name: "Demo Staff Member",
    expires_at: new Date(Date.now() + 8 * HOUR).toISOString(),
    idle_expires_at: new Date(Date.now() + idle).toISOString(),
    idle_timeout_seconds: (30 * MIN) / 1_000,
    dev_auth: true,
    oidc: true,
  };
}

const server = createServer(async (req, res) => {
  res.setHeader("Content-Security-Policy", CSP);
  res.setHeader("Cross-Origin-Opener-Policy", "same-origin");
  const url = new URL(req.url ?? "/", "http://localhost");
  const jar = cookies(req);
  const scenario = (jar["mock_scenario"] ?? process.env["MOCK_SCENARIO"] ?? "busy") as Scenario;
  const role = jar["mock_role"];
  // Per browser, so tests that run side by side cannot extend each other's session.
  const extended = jar["mock_extended"] === "1";

  if (url.pathname === "/auth/session") {
    return role
      ? json(res, 200, session(role, scenario, extended))
      : json(res, 401, { authenticated: false, dev_auth: true, oidc: true });
  }
  if (url.pathname === "/auth/dev-login") {
    const next = String(JSON.parse((await readBody(req)).toString())["role"]);
    // A new sign-in is a new session, with its own idle time.
    res.setHeader("Set-Cookie", [
      `mock_role=${next}; Path=/; SameSite=Strict`,
      "mock_extended=; Path=/; Max-Age=0",
      "mock_opened=; Path=/; Max-Age=0",
    ]);
    return json(res, 200, session(next, scenario, false));
  }
  // A sign-in leaves for another site, and comes back to "/" as the server's callback does.
  if (url.pathname === "/auth/login") {
    res.writeHead(302, { Location: `http://localhost:${PORT}/sign-in-elsewhere` });
    return res.end();
  }
  if (url.pathname === "/sign-in-elsewhere") {
    res.writeHead(200, { "Content-Type": MIME[".html"] });
    return res.end(`<a href="http://127.0.0.1:${PORT}/auth/callback">Continue</a>`);
  }
  if (url.pathname === "/auth/callback") {
    res.writeHead(302, { Location: "/" });
    return res.end();
  }
  if (url.pathname === "/auth/logout") {
    res.setHeader("Set-Cookie", "mock_role=; Path=/; Max-Age=0");
    res.writeHead(204);
    return res.end();
  }
  if (url.pathname === "/api/v1/ops/snapshot") {
    if (scenario === "down") return json(res, 503, {});
    return json(res, 200, role === "readonly_observer" ? { ...OPS, security: undefined } : OPS);
  }
  if (url.pathname.startsWith("/sauti.v1.ConsoleService/")) {
    const method = url.pathname.split("/").pop() ?? "";
    const raw = await readBody(req);
    // Also per browser: the stream and a refresh must show the board at the same moment.
    const opened = Number(jar["mock_opened"]) || Date.now();
    if (!jar["mock_opened"] && (method === "WatchBoard" || method === "GetBoardSnapshot"))
      res.appendHeader("Set-Cookie", `mock_opened=${opened}; Path=/`);
    if (method === "WatchBoard") {
      if (scenario === "down")
        return json(res, 503, { code: "unavailable", message: "stream unavailable" });
      res.writeHead(200, { "Content-Type": "application/connect+json" });
      const send = () =>
        res.write(
          envelope(
            0,
            toJson(
              pb.WatchBoardResponseSchema,
              create(pb.WatchBoardResponseSchema, {
                snapshot: snapshot(scenario, Date.now() - opened),
              }),
            ),
          ),
        );
      send();
      const id = setInterval(send, 5_000);
      req.socket.on("close", () => clearInterval(id));
      return;
    }
    if (scenario === "down")
      return json(res, 503, { code: "unavailable", message: "store unavailable" });
    // As on the server, a call that nobody asked for does not extend the session.
    if (method === "GetBoardSnapshot" && !req.headers["sauti-unattended"])
      res.appendHeader("Set-Cookie", "mock_extended=1; Path=/");
    const handler = RPC[method];
    const body = raw.length ? JSON.parse(raw.toString()) : {};
    if (method === "FindIncident" && !isReference(body.reference))
      return json(res, 400, { code: "invalid_argument", message: "no case has this reference" });
    // Writes answer with an empty message: the UI refetches, tests assert the request.
    return json(res, 200, handler ? handler(body, scenario, Date.now() - opened) : {});
  }

  if (url.pathname === "/map-style.json") {
    const background = { id: "bg", type: "background", paint: { "background-color": "#eef2ee" } };
    return json(res, 200, { version: 8, sources: {}, layers: [background] });
  }

  const rel = normalize(url.pathname).replace(/^\/+/, "") || "index.html";
  try {
    const file = await readFile(join(DIST, rel));
    res.writeHead(200, { "Content-Type": MIME[extname(rel)] ?? "application/octet-stream" });
    res.end(file);
  } catch {
    res.writeHead(404);
    res.end();
  }
});

server.listen(PORT, "127.0.0.1", () => console.log(`mock console-api on http://127.0.0.1:${PORT}`));
