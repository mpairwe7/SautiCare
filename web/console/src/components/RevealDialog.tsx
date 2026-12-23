import { Code, ConnectError } from "@connectrpc/connect";
import { Eye, Lock, X } from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";
import { RevealReason } from "../gen/sauti/v1/console_pb";
import { consoleClient } from "../lib/client";

interface RevealDialogProps {
  open: boolean;
  incidentId: string;
  reference: string;
  onClose: () => void;
}

interface RevealedSecret {
  incidentId: string;
  phone: string;
  expiresAtMs: number;
  maxTtl: number;
}

const REASONS: Array<{ value: RevealReason; label: string; help: string }> = [
  {
    value: RevealReason.CALLBACK,
    label: "Caller callback",
    help: "Direct return call to verify emergency details or dropped session.",
  },
  {
    value: RevealReason.SAFETY_ESCALATION,
    label: "Safety escalation",
    help: "Urgent coordinator intervention for unaccepted or overdue dispatch.",
  },
  {
    value: RevealReason.DSR_VERIFICATION,
    label: "DSR identity check",
    help: "Verify caller identity for a statutory data-subject request.",
  },
  {
    value: RevealReason.LEGAL_ORDER,
    label: "Legal order",
    help: "Documented lawful directive requiring caller contact details.",
  },
];

export function RevealDialog({ open, incidentId, reference, onClose }: RevealDialogProps) {
  const dialogRef = useRef<HTMLDialogElement | null>(null);
  const reqGenRef = useRef(0);
  const abortRef = useRef<AbortController | null>(null);

  const [reason, setReason] = useState<RevealReason>(RevealReason.UNSPECIFIED);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [needsStepUp, setNeedsStepUp] = useState(false);
  const [secret, setSecret] = useState<RevealedSecret | null>(null);
  const [remainingSec, setRemainingSec] = useState(0);

  const clearSecret = useCallback(() => {
    reqGenRef.current += 1;
    abortRef.current?.abort();
    abortRef.current = null;
    setBusy(false);
    setSecret(null);
    setRemainingSec(0);
    setError(null);
    setNeedsStepUp(false);
    setReason(RevealReason.UNSPECIFIED);
  }, []);

  useEffect(() => {
    const dlg = dialogRef.current;
    if (!dlg) return;
    if (open) {
      clearSecret();
      if (!dlg.open) dlg.showModal();
    } else if (dlg.open) {
      clearSecret();
      dlg.close();
    }
  }, [open, clearSecret]);

  useEffect(() => {
    if (!secret) return;
    const tick = () => {
      const left = Math.ceil((secret.expiresAtMs - Date.now()) / 1000);
      if (left <= 0) {
        setSecret(null);
        setRemainingSec(0);
      } else {
        setRemainingSec(left);
      }
    };
    tick();
    const id = setInterval(tick, 500);
    return () => clearInterval(id);
  }, [secret]);

  useEffect(() => {
    return () => {
      reqGenRef.current += 1;
      abortRef.current?.abort();
      abortRef.current = null;
    };
  }, []);

  const handleReveal = async () => {
    if (reason === RevealReason.UNSPECIFIED) {
      setError("Select an explicit reason before revealing the caller number.");
      return;
    }
    const gen = reqGenRef.current + 1;
    reqGenRef.current = gen;
    abortRef.current?.abort();
    const controller = new AbortController();
    abortRef.current = controller;

    setBusy(true);
    setError(null);
    try {
      const res = await consoleClient.revealCallerPhone(
        { incidentId, reason },
        { signal: controller.signal },
      );
      if (reqGenRef.current !== gen || controller.signal.aborted) return;
      const maxTtl = res.ttlSeconds > 0 ? res.ttlSeconds : 60;
      setSecret({
        incidentId,
        phone: res.phoneE164,
        expiresAtMs: Date.now() + maxTtl * 1000,
        maxTtl,
      });
      setRemainingSec(maxTtl);
    } catch (err) {
      if (reqGenRef.current !== gen || controller.signal.aborted) return;
      setNeedsStepUp(err instanceof ConnectError && err.code === Code.FailedPrecondition);
      setError(err instanceof Error ? err.message : "Reveal denied or unavailable.");
    } finally {
      if (reqGenRef.current === gen) {
        setBusy(false);
        abortRef.current = null;
      }
    }
  };

  const handleClose = () => {
    clearSecret();
    onClose();
  };

  const visibleSecret = secret && secret.incidentId === incidentId ? secret : null;

  return (
    <dialog
      ref={dialogRef}
      aria-labelledby="reveal-dialog-title"
      onCancel={(e) => {
        e.preventDefault();
        e.stopPropagation();
        handleClose();
      }}
      className="m-auto w-[min(100vw-1.5rem,28rem)] max-w-md rounded-xl border border-line-strong bg-panel p-0 text-ink shadow-xl"
    >
      <div className="console-card flex items-start justify-between gap-3 border-b border-line">
        <div className="flex min-w-0 items-center gap-2.5">
          <Lock className="h-5 w-5 shrink-0 text-t-red" aria-hidden="true" />
          <div className="min-w-0">
            <h2 id="reveal-dialog-title" className="text-lg font-bold text-ink">
              Audited caller reveal
            </h2>
            <p className="text-base text-muted tabular-nums">Incident {reference}</p>
          </div>
        </div>
        <button
          type="button"
          onClick={handleClose}
          aria-label="Close reveal dialog"
          className="console-icon-btn rounded-md text-muted hover:bg-canvas hover:text-ink"
        >
          <X className="h-4 w-4" aria-hidden="true" />
        </button>
      </div>

      <div className="console-card space-y-4">
        <p className="rounded-lg border border-t-yellow/30 bg-amber-tint px-3 py-2 text-base text-t-yellow">
          An immutable entry is written to the operational reveal log and tamper-evident audit
          ledger <strong>before</strong> the sealed phone number is decrypted. The number stays in
          memory only and clears automatically after 60 seconds.
        </p>

        {visibleSecret ? (
          <div className="space-y-3 rounded-lg border border-line-strong bg-canvas p-4">
            <div className="flex items-center justify-between">
              <span className="text-sm font-semibold uppercase text-muted">
                Caller number (auto-clears)
              </span>
              <span className="rounded-full bg-red-tint px-2 py-0.5 text-sm font-bold text-t-red tabular-nums">
                {remainingSec}s remaining
              </span>
            </div>
            <div className="break-all font-mono text-2xl font-bold text-ink tabular-nums">
              {visibleSecret.phone}
            </div>
            <progress
              value={remainingSec}
              max={visibleSecret.maxTtl}
              aria-label="Seconds remaining before caller number clears"
              className="h-2 w-full overflow-hidden rounded-full accent-t-red"
            />
            <button
              type="button"
              onClick={clearSecret}
              className="w-full rounded-lg border border-line-strong bg-panel px-3 py-2 text-base font-semibold text-ink hover:bg-canvas"
            >
              Clear now
            </button>
          </div>
        ) : (
          <fieldset className="space-y-2">
            <legend className="text-sm font-semibold uppercase text-muted">Justification</legend>
            {REASONS.map((item) => (
              <label
                key={item.value}
                className={`flex cursor-pointer items-start gap-2.5 rounded-lg border p-2.5 transition-colors ${
                  reason === item.value
                    ? "border-brand bg-lime-tint/60"
                    : "border-line hover:border-line-strong"
                }`}
              >
                <input
                  type="radio"
                  name="reveal-reason"
                  value={item.value}
                  checked={reason === item.value}
                  onChange={() => setReason(item.value)}
                  className="mt-1"
                />
                <span>
                  <span className="block text-base font-semibold text-ink">{item.label}</span>
                  <span className="block text-base text-muted">{item.help}</span>
                </span>
              </label>
            ))}
          </fieldset>
        )}

        {error ? (
          <div role="alert" className="space-y-2 text-base font-semibold text-t-red">
            <p>{error}</p>
            {needsStepUp ? (
              <a
                href="/auth/login?step_up=1"
                className="inline-flex min-h-11 items-center rounded-md border border-t-red/40 bg-red-tint px-3 py-2 text-base font-bold text-t-red underline-offset-2 hover:underline"
              >
                Re-authenticate via SSO
              </a>
            ) : null}
          </div>
        ) : null}
      </div>

      <div className="console-gutter flex flex-wrap justify-end gap-2 border-t border-line py-3">
        <button
          type="button"
          onClick={handleClose}
          className="rounded-lg border border-line-strong bg-panel px-3.5 py-2 text-base font-semibold text-ink hover:bg-canvas"
        >
          Close
        </button>
        {!visibleSecret ? (
          <button
            type="button"
            disabled={busy || reason === RevealReason.UNSPECIFIED}
            onClick={() => void handleReveal()}
            className="inline-flex items-center gap-2 rounded-lg bg-brand px-3.5 py-2 text-base font-semibold text-lime disabled:cursor-not-allowed disabled:opacity-50"
          >
            <Eye className="h-4 w-4" aria-hidden="true" />
            {busy ? "Logging & decrypting…" : "Log & reveal"}
          </button>
        ) : null}
      </div>
    </dialog>
  );
}
