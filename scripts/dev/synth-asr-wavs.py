#!/usr/bin/env python3
"""Write synthetic 16 kHz mono PCM WAVE clips for DEV ASR wiring and CPU benches.

These files are tones and silence. They are not caller recordings, not a
clinical corpus, and not a Luganda evaluation set (ADR-0052, ADR-0053).
"""
from __future__ import annotations

import argparse
import math
import struct
import wave
from pathlib import Path


def write_wav(path: Path, seconds: float, freq: float | None) -> None:
    rate = 16000
    n = max(1, int(rate * seconds))
    frames = bytearray()
    for i in range(n):
        if freq is None:
            sample = 0
        else:
            sample = int(8000 * math.sin(2 * math.pi * freq * i / rate))
        frames += struct.pack("<h", sample)
    path.parent.mkdir(parents=True, exist_ok=True)
    with wave.open(str(path), "wb") as wav:
        wav.setnchannels(1)
        wav.setsampwidth(2)
        wav.setframerate(rate)
        wav.writeframes(bytes(frames))


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("outdir", type=Path)
    args = parser.parse_args()
    clips = (
        ("silence-200ms.wav", 0.2, None),
        ("tone-200ms.wav", 0.2, 440.0),
        ("tone-1s.wav", 1.0, 440.0),
        ("tone-2s.wav", 2.0, 523.25),
        ("tone-4s.wav", 4.0, 349.23),
        ("tone-8s.wav", 8.0, 392.00),
    )
    for name, seconds, freq in clips:
        write_wav(args.outdir / name, seconds, freq)
    print(f"wrote {len(clips)} synthetic WAVE files to {args.outdir}")


if __name__ == "__main__":
    main()
