import { Code, ConnectError } from "@connectrpc/connect";
import { useCallback, useEffect, useRef, useState } from "react";
import type { BoardSnapshot } from "../gen/sauti/v1/console_pb";
import { consoleClient } from "./client";

export type StreamStatus = "connecting" | "live" | "reconnecting" | "error";

function snapshotFreshnessMs(snap: BoardSnapshot): number {
  const ts = snap.generatedAt;
  if (!ts) return Date.now();
  const ms = Number(ts.seconds) * 1000 + Math.floor(ts.nanos / 1_000_000);
  return Number.isFinite(ms) && ms > 0 ? Math.min(Date.now(), ms) : Date.now();
}

export function useBoardStream(
  enabled: boolean,
  includeTerminal: boolean,
  onAuthExpired?: () => void,
): {
  snapshot: BoardSnapshot | null;
  status: StreamStatus;
  error: string | null;
  lastReceivedMs: number | null;
  refreshNow: () => Promise<void>;
  reconnectNow: () => void;
} {
  const [snapshot, setSnapshot] = useState<BoardSnapshot | null>(null);
  const [status, setStatus] = useState<StreamStatus>("connecting");
  const [error, setError] = useState<string | null>(null);
  const [lastReceivedMs, setLastReceivedMs] = useState<number | null>(null);
  const refreshSeqRef = useRef(0);
  const reconnectRef = useRef<(() => void) | null>(null);
  const authExpiredRef = useRef(onAuthExpired);
  authExpiredRef.current = onAuthExpired;

  const reconnectNow = useCallback(() => {
    reconnectRef.current?.();
  }, []);

  const refreshNow = useCallback(async () => {
    const seq = refreshSeqRef.current + 1;
    refreshSeqRef.current = seq;
    try {
      const res = await consoleClient.getBoardSnapshot({ includeTerminal });
      if (refreshSeqRef.current !== seq) return;
      if (res.snapshot) {
        setSnapshot(res.snapshot);
        setLastReceivedMs(snapshotFreshnessMs(res.snapshot));
        setError(null);
      }
    } catch (err) {
      if (refreshSeqRef.current !== seq) return;
      if (err instanceof ConnectError && err.code === Code.Unauthenticated) {
        authExpiredRef.current?.();
        return;
      }
      setError(err instanceof Error ? err.message : "Board refresh failed");
    }
  }, [includeTerminal]);

  useEffect(() => {
    refreshSeqRef.current += 1;
    if (!enabled) return;
    let active = true;
    let attempt = 0;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let controller = new AbortController();
    let inFlight = false;

    const connect = async () => {
      if (!active || inFlight) return;
      inFlight = true;
      const myController = new AbortController();
      controller = myController;
      setStatus(attempt === 0 ? "connecting" : "reconnecting");
      try {
        for await (const msg of consoleClient.watchBoard(
          { includeTerminal },
          { signal: myController.signal },
        )) {
          if (!active || myController.signal.aborted) return;
          if (msg.snapshot) {
            refreshSeqRef.current += 1;
            setSnapshot(msg.snapshot);
            setLastReceivedMs(snapshotFreshnessMs(msg.snapshot));
            setStatus("live");
            setError(null);
            attempt = 0;
          }
        }
        if (!active || myController.signal.aborted) return;
        attempt += 1;
        setStatus("reconnecting");
      } catch (err) {
        if (!active || myController.signal.aborted) return;
        if (err instanceof ConnectError && err.code === Code.Unauthenticated) {
          setStatus("error");
          setError("Session expired. Sign in again.");
          authExpiredRef.current?.();
          return;
        }
        attempt += 1;
        setStatus(attempt > 3 ? "error" : "reconnecting");
        setError(err instanceof Error ? err.message : "Live stream disconnected");
        const fallbackSeq = refreshSeqRef.current + 1;
        refreshSeqRef.current = fallbackSeq;
        try {
          const fallback = await consoleClient.getBoardSnapshot({ includeTerminal });
          if (
            active &&
            !myController.signal.aborted &&
            refreshSeqRef.current === fallbackSeq &&
            fallback.snapshot
          ) {
            setSnapshot(fallback.snapshot);
            setLastReceivedMs(snapshotFreshnessMs(fallback.snapshot));
          }
        } catch (fbErr) {
          if (!active || myController.signal.aborted) {
            return;
          }
          if (
            refreshSeqRef.current === fallbackSeq &&
            fbErr instanceof ConnectError &&
            fbErr.code === Code.Unauthenticated
          ) {
            setStatus("error");
            setError("Session expired. Sign in again.");
            authExpiredRef.current?.();
            return;
          }
        }
      } finally {
        if (controller === myController) {
          inFlight = false;
        }
      }
      if (active && controller === myController) {
        const baseMs = Math.min(15_000, 1000 * 2 ** Math.min(attempt, 4));
        const delayMs = Math.round(baseMs * (0.75 + Math.random() * 0.5));
        timer = setTimeout(() => {
          timer = undefined;
          void connect();
        }, delayMs);
      }
    };

    const handleReconnectNow = () => {
      if (!active) return;
      if (timer) {
        clearTimeout(timer);
        timer = undefined;
      }
      attempt = 0;
      if (inFlight) {
        controller.abort();
        inFlight = false;
      }
      void connect();
    };
    const handleOnline = () => {
      if (timer) handleReconnectNow();
    };
    const handleVisibility = () => {
      if (document.visibilityState === "visible" && timer) {
        handleReconnectNow();
      }
    };

    reconnectRef.current = handleReconnectNow;
    window.addEventListener("online", handleOnline);
    document.addEventListener("visibilitychange", handleVisibility);
    void connect();

    return () => {
      active = false;
      reconnectRef.current = null;
      refreshSeqRef.current += 1;
      controller.abort();
      if (timer) clearTimeout(timer);
      window.removeEventListener("online", handleOnline);
      document.removeEventListener("visibilitychange", handleVisibility);
    };
  }, [enabled, includeTerminal]);

  return { snapshot, status, error, lastReceivedMs, refreshNow, reconnectNow };
}
