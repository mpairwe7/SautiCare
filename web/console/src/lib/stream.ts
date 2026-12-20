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
  refreshNow: () => Promise<void>;
} {
  const [snapshot, setSnapshot] = useState<BoardSnapshot | null>(null);
  const [status, setStatus] = useState<StreamStatus>("connecting");
  const [error, setError] = useState<string | null>(null);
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

    const connect = async () => {
      if (!active) return;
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
      }
      if (active) {
        const delayMs = Math.min(15_000, 1000 * 2 ** Math.min(attempt, 4));
        timer = setTimeout(() => {
          void connect();
        }, delayMs);
      }
    };

    void connect();

    return () => {
      active = false;
      refreshSeqRef.current += 1;
      controller.abort();
      if (timer) clearTimeout(timer);
    };
  }, [enabled, includeTerminal]);

  return { snapshot, status, error, refreshNow };
}
