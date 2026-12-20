// @vitest-environment jsdom
import { create } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { BoardSnapshotSchema, WatchBoardResponseSchema } from "../gen/sauti/v1/console_pb";
import { useBoardStream } from "./stream";

const mocks = vi.hoisted(() => ({
  watchBoard: vi.fn(),
  getBoardSnapshot: vi.fn(),
}));

vi.mock("./client", () => ({
  consoleClient: {
    watchBoard: mocks.watchBoard,
    getBoardSnapshot: mocks.getBoardSnapshot,
  },
}));

type StreamResult = ReturnType<typeof useBoardStream>;

function StreamHarness(props: { onState: (s: StreamResult) => void; onAuthExpired?: () => void }) {
  const state = useBoardStream(true, false, props.onAuthExpired);
  props.onState(state);
  return <div>{state.status}</div>;
}

describe("useBoardStream", () => {
  let container: HTMLDivElement;
  let root: Root;

  beforeEach(() => {
    (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
    container = document.createElement("div");
    document.body.appendChild(container);
    root = createRoot(container);
    mocks.watchBoard.mockReset();
    mocks.getBoardSnapshot.mockReset();
  });

  afterEach(async () => {
    await act(async () => {
      root.unmount();
    });
    container.remove();
    vi.useRealTimers();
  });

  it("streams snapshots, sets live status, and updates lastReceivedMs", async () => {
    const snap = create(BoardSnapshotSchema, { totalActiveCount: 3 });
    mocks.watchBoard.mockImplementation(async function* () {
      yield create(WatchBoardResponseSchema, { snapshot: snap });
      await new Promise(() => {});
    });

    const latest: { current: StreamResult | null } = { current: null };
    await act(async () => {
      root.render(
        <StreamHarness
          onState={(s) => {
            latest.current = s;
          }}
        />,
      );
    });
    await act(async () => {
      await Promise.resolve();
    });

    expect(latest.current?.status).toBe("live");
    expect(latest.current?.snapshot?.totalActiveCount).toBe(3);
    expect(latest.current?.lastReceivedMs).not.toBeNull();
  });

  it("triggers onAuthExpired on Unauthenticated without reconnecting", async () => {
    const onExpired = vi.fn();
    mocks.watchBoard.mockImplementation(async function* () {
      yield* [];
      throw new ConnectError("session revoked", Code.Unauthenticated);
    });

    await act(async () => {
      root.render(<StreamHarness onState={() => {}} onAuthExpired={onExpired} />);
    });
    await act(async () => {
      await Promise.resolve();
    });

    expect(onExpired).toHaveBeenCalledTimes(1);
    expect(mocks.getBoardSnapshot).not.toHaveBeenCalled();
  });

  it("falls back to unary snapshot on stream failure and reconnects immediately on online event", async () => {
    vi.useFakeTimers();
    const snap1 = create(BoardSnapshotSchema, { totalActiveCount: 2 });
    const snap2 = create(BoardSnapshotSchema, { totalActiveCount: 5 });

    let call = 0;
    mocks.watchBoard.mockImplementation(async function* () {
      call += 1;
      if (call === 1) {
        yield* [];
        throw new ConnectError("temporary outage", Code.Unavailable);
      }
      yield create(WatchBoardResponseSchema, { snapshot: snap2 });
      await new Promise(() => {});
    });
    mocks.getBoardSnapshot.mockResolvedValue({ snapshot: snap1 });

    const latest: { current: StreamResult | null } = { current: null };
    await act(async () => {
      root.render(
        <StreamHarness
          onState={(s) => {
            latest.current = s;
          }}
        />,
      );
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(mocks.getBoardSnapshot).toHaveBeenCalledTimes(1);
    expect(latest.current?.snapshot?.totalActiveCount).toBe(2);
    expect(latest.current?.status).toBe("reconnecting");

    await act(async () => {
      window.dispatchEvent(new Event("online"));
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(call).toBe(2);
    expect(latest.current?.status).toBe("live");
    expect(latest.current?.snapshot?.totalActiveCount).toBe(5);
  });
});
