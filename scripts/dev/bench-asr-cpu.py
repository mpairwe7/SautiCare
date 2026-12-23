#!/usr/bin/env python3
"""CPU inference benchmark for the loopback DEV/TEST ASR sidecar.

Uses synthetic WAVE audio only. Does not measure clinical WER, Luganda
accuracy, or production SALT capacity (ADR-0052, ADR-0054).
"""
from __future__ import annotations

import argparse
import json
import math
import os
import statistics
import subprocess
import sys
import threading
import time
import urllib.error
import urllib.request
from pathlib import Path


def percentile(samples: list[float], p: float) -> float:
    ordered = sorted(samples)
    if not ordered:
        return float("nan")
    if len(ordered) == 1:
        return ordered[0]
    rank = (len(ordered) - 1) * (p / 100.0)
    lo = math.floor(rank)
    hi = math.ceil(rank)
    if lo == hi:
        return ordered[int(rank)]
    return ordered[lo] * (hi - rank) + ordered[hi] * (rank - lo)


def post(url: str, audio: bytes, timeout: float) -> tuple[int, str, float]:
    req = urllib.request.Request(url, data=audio, method="POST")
    req.add_header("Content-Type", "audio/wav")
    req.add_header("X-Sauti-Synthetic", "1")
    started = time.perf_counter()
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            body = resp.read().decode()
            return resp.status, body, time.perf_counter() - started
    except urllib.error.HTTPError as err:
        body = err.read().decode()
        return err.code, body, time.perf_counter() - started


def health(base: str) -> dict:
    with urllib.request.urlopen(base + "/healthz", timeout=5) as resp:
        return json.loads(resp.read().decode())


def rss_kb(pid: int) -> int | None:
    try:
        for line in Path(f"/proc/{pid}/status").read_text().splitlines():
            if line.startswith("VmRSS:"):
                return int(line.split()[1])
    except OSError:
        return None
    return None


def child_rss_kb(pid: int) -> list[tuple[int, int, str]]:
    out = []
    for entry in Path("/proc").iterdir():
        if not entry.name.isdigit():
            continue
        try:
            stat = (entry / "stat").read_text().split()
            ppid = int(stat[3])
            if ppid != pid:
                continue
            comm = (entry / "comm").read_text().strip()
            rss = rss_kb(int(entry.name))
            if rss is not None:
                out.append((int(entry.name), rss, comm))
        except (OSError, IndexError, ValueError):
            continue
    return out


def find_sidecar_pid(port: int) -> int | None:
    try:
        text = subprocess.check_output(["ss", "-ltnp"], text=True)
    except (OSError, subprocess.CalledProcessError):
        return None
    needle = f"127.0.0.1:{port}"
    for line in text.splitlines():
        if needle not in line or "pid=" not in line:
            continue
        try:
            return int(line.split("pid=")[1].split(",")[0].split(")")[0])
        except (IndexError, ValueError):
            continue
    return None


def summarize(name: str, samples: list[float]) -> dict:
    return {
        "name": name,
        "n": len(samples),
        "min_s": min(samples),
        "p50_s": percentile(samples, 50),
        "p95_s": percentile(samples, 95),
        "max_s": max(samples),
        "mean_s": statistics.fmean(samples),
    }


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--url", default=os.environ.get("SAUTI_ASR_URL", "http://127.0.0.1:8178"))
    parser.add_argument("--wav-dir", type=Path, required=True)
    parser.add_argument("--timeout-url", default="", help="optional sidecar URL with a short request timeout")
    parser.add_argument("--latency-n", type=int, default=30)
    parser.add_argument("--clip-n", type=int, default=12)
    args = parser.parse_args()

    base = args.url.rstrip("/")
    transcribe = base + "/v1/transcribe?language=en"
    info = health(base)
    print("health", json.dumps(info, sort_keys=True))
    if info.get("role") != "dev-test-asr":
        print("refusing: listener is not the SautiCare DEV/TEST sidecar", file=sys.stderr)
        return 1

    clips = {
        "0.2s": (args.wav_dir / "tone-200ms.wav").read_bytes(),
        "1s": (args.wav_dir / "tone-1s.wav").read_bytes(),
        "2s": (args.wav_dir / "tone-2s.wav").read_bytes(),
        "4s": (args.wav_dir / "tone-4s.wav").read_bytes(),
        "8s": (args.wav_dir / "tone-8s.wav").read_bytes(),
        "silence-0.2s": (args.wav_dir / "silence-200ms.wav").read_bytes(),
    }

    print("warmup")
    for i in range(3):
        code, body, dt = post(transcribe, clips["0.2s"], 25)
        print(f"  warmup[{i}] status={code} latency_s={dt:.3f} body={body.strip()}")
        if code != 200:
            return 1

    latency = []
    print(f"latency n={args.latency_n} clip=0.2s")
    for i in range(args.latency_n):
        code, body, dt = post(transcribe, clips["0.2s"], 25)
        if code != 200:
            print(f"  sample[{i}] unexpected status={code} body={body.strip()}")
            return 1
        latency.append(dt)
    lat = summarize("latency-0.2s", latency)
    print("latency_summary", json.dumps(lat))

    clip_summaries = []
    for name, audio in clips.items():
        if name == "0.2s":
            continue
        samples = []
        n = args.clip_n if name != "silence-0.2s" else 8
        print(f"clip {name} n={n}")
        for _ in range(n):
            code, _, dt = post(transcribe, audio, 25)
            if code != 200:
                print(f"  clip {name} status={code}")
                return 1
            samples.append(dt)
        summary = summarize(f"latency-{name}", samples)
        clip_summaries.append(summary)
        print("clip_summary", json.dumps(summary))

    seq_n = 20
    print(f"throughput sequential n={seq_n} clip=2s")
    t0 = time.perf_counter()
    seq_ok = 0
    for _ in range(seq_n):
        code, _, _ = post(transcribe, clips["2s"], 25)
        if code == 200:
            seq_ok += 1
    elapsed = time.perf_counter() - t0
    throughput = {
        "n": seq_n,
        "ok": seq_ok,
        "elapsed_s": elapsed,
        "rps": seq_ok / elapsed if elapsed else 0.0,
    }
    print("throughput", json.dumps(throughput))

    print("busy/503 concurrent pair")
    busy_codes: list[int] = []
    ok_codes: list[int] = []
    for _ in range(8):
        results: list[tuple[int, str, float]] = []

        def worker() -> None:
            results.append(post(transcribe, clips["2s"], 25))

        threads = [threading.Thread(target=worker) for _ in range(2)]
        for thread in threads:
            thread.start()
        for thread in threads:
            thread.join()
        codes = sorted(item[0] for item in results)
        print("  pair", codes)
        for code, _, _ in results:
            if code == 503:
                busy_codes.append(code)
            elif code == 200:
                ok_codes.append(code)
            else:
                print("  unexpected concurrent status", code)
                return 1
        time.sleep(0.05)
    busy = {"pairs": 8, "ok": len(ok_codes), "busy_503": len(busy_codes)}
    print("busy_summary", json.dumps(busy))

    timeout_summary = None
    if args.timeout_url:
        tbase = args.timeout_url.rstrip("/")
        print("timeout", tbase)
        codes = []
        samples = []
        for i in range(5):
            code, body, dt = post(tbase + "/v1/transcribe?language=en", clips["2s"], 25)
            print(f"  timeout[{i}] status={code} latency_s={dt:.3f} body={body.strip()}")
            codes.append(code)
            samples.append(dt)
        timeout_summary = {"n": 5, "codes": codes, "p50_s": percentile(samples, 50)}
        print("timeout_summary", json.dumps(timeout_summary))

    port = int(base.rsplit(":", 1)[1])
    pid = find_sidecar_pid(port)
    memory = {"sidecar_pid": pid, "sidecar_rss_kb": rss_kb(pid) if pid else None, "children": []}
    peak_child = 0
    if pid:
        stop = threading.Event()

        def sampler() -> None:
            nonlocal peak_child
            while not stop.is_set():
                for child_pid, rss, comm in child_rss_kb(pid):
                    memory["children"].append({"pid": child_pid, "rss_kb": rss, "comm": comm})
                    peak_child = max(peak_child, rss)
                time.sleep(0.02)

        thread = threading.Thread(target=sampler)
        thread.start()
        post(transcribe, clips["8s"], 25)
        time.sleep(0.05)
        stop.set()
        thread.join()
    memory["peak_child_rss_kb"] = peak_child or None
    print("memory", json.dumps(memory))

    report = {
        "identity": info,
        "latency_0_2s": lat,
        "clips": clip_summaries,
        "throughput": throughput,
        "busy": busy,
        "timeout": timeout_summary,
        "memory": memory,
    }
    print("report", json.dumps(report))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
