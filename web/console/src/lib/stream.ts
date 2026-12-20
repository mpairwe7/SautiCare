import { Code, ConnectError } from "@connectrpc/connect";
import { useCallback, useEffect, useRef, useState } from "react";
import type { BoardSnapshot } from "../gen/sauti/v1/console_pb";
import { consoleClient } from "./client";

export type StreamStatus = "connecting" | "live" | "reconnecting" | "error";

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
} {
  const [snapshot, setSnapshot] = useState<BoardSnapshot | null>(null);
  const [status, setStatus] = useState<StreamStatus>("connecting");
  const [error, setError] = useState<string | null>(null);
  const [lastReceivedMs, setLastReceivedMs] = useState<number | null>(null);
  const refreshSeqRef = useRef(0);
  const authExpiredRef = useRef(onAuthExpired);
  authExpiredRef.current = onAuthExpired;

  const refreshNow = useCallback(async () => {
    const seq = refreshSeqRef.current + 1;
    refreshSeqRef.current = seq;
    try {
      const res = await consoleClient.getBoardSnapshot({ includeTerminal });
      if (refreshSeqRef.current !== seq) return;
      if (res.snapshot) {
        setSnapshot(res.snapshot);
        setLastReceivedMs(Date.now());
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
      controller = new AbortController();
      setStatus(attempt === 0 ? "connecting" : "reconnecting");
      try {
        for await (const msg of consoleClient.watchBoard(
          { includeTerminal },
          { signal: controller.signal },
        )) {
          if (!active) return;
          if (msg.snapshot) {
            refreshSeqRef.current += 1;
            setSnapshot(msg.snapshot);
            setLastReceivedMs(Date.now());
            setStatus("live");
            setError(null);
            attempt = 0;
          }
        }
        if (!active) return;
        attempt += 1;
        setStatus("reconnecting");
      } catch (err) {
        if (!active || controller.signal.aborted) return;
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
          if (active && refreshSeqRef.current === fallbackSeq && fallback.snapshot) {
            setSnapshot(fallback.snapshot);
            setLastReceivedMs(Date.now());
          }
        } catch (fbErr) {
          if (!active || controller.signal.aborted) {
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
        inFlight = false;
      }
      if (active) {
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
        attempt = 0;
        void connect();
      }
    };
    const handleVisibility = () => {
      if (document.visibilityState === "visible") {
        handleReconnectNow();
      }
    };

    window.addEventListener("online", handleReconnectNow);
    document.addEventListener("visibilitychange", handleVisibility);
    void connect();

    return () => {
      active = false;
      refreshSeqRef.current += 1;
      controller.abort();
      if (timer) clearTimeout(timer);
      window.removeEventListener("online", handleReconnectNow);
      document.removeEventListener("visibilitychange", handleVisibility);
    };
  }, [enabled, includeTerminal]);

  return { snapshot, status, error, lastReceivedMs, refreshNow };
}
