#!/usr/bin/env python3
"""Generate latency and interval distribution plots from load tester metrics."""

from __future__ import annotations

import argparse
import json
import os
from pathlib import Path
from statistics import mean, quantiles
from typing import Iterable, List

import matplotlib.pyplot as plt


def main() -> None:
    args = parse_args()
    metrics = load_metrics(Path(args.metrics))

    output_dir = Path(args.output_dir)
    output_dir.mkdir(parents=True, exist_ok=True)

    read_latencies = [rec["latency_ms"] for rec in metrics if rec["operation"] == "read" and rec["status"] != "error"]
    write_latencies = [rec["latency_ms"] for rec in metrics if rec["operation"] == "write" and rec["status"] != "error"]
    intervals = [rec["interval_since_write_ms"] for rec in metrics if rec["operation"] == "read" and rec.get("interval_since_write_ms") is not None]

    if read_latencies:
        summary("Read latency (ms)", read_latencies)
        plot_histogram(
            read_latencies,
            "Read Latency Distribution",
            "Latency (ms)",
            output_dir / f"{args.prefix}read_latency.png",
        )
    else:
        print("No read latencies found in metrics; skipping read latency plot")

    if write_latencies:
        summary("Write latency (ms)", write_latencies)
        plot_histogram(
            write_latencies,
            "Write Latency Distribution",
            "Latency (ms)",
            output_dir / f"{args.prefix}write_latency.png",
        )
    else:
        print("No write latencies found in metrics; skipping write latency plot")

    if intervals:
        summary("Read-after-write interval (ms)", intervals)
        plot_histogram(
            intervals,
            "Read/Write Interval Distribution",
            "Interval since last write (ms)",
            output_dir / f"{args.prefix}read_write_interval.png",
        )
    else:
        print("No interval data present; ensure load tester was configured to track intervals")


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser(description="Generate latency distribution plots from load tester metrics")
    parser.add_argument("metrics", help="Path to metrics JSON emitted by cmd/loadtester")
    parser.add_argument(
        "--output-dir",
        default="plots",
        help="Directory to write plots (default: plots)",
    )
    parser.add_argument(
        "--prefix",
        default="",
        help="Optional filename prefix for generated plots",
    )
    return parser.parse_args()


def load_metrics(path: Path) -> List[dict]:
    if not path.exists():
        raise FileNotFoundError(f"Metrics file not found: {path}")

    with path.open("r", encoding="utf-8") as fh:
        payload = json.load(fh)

    records = payload.get("records")
    if records is None:
        raise ValueError("Metrics JSON missing 'records' array")

    if not isinstance(records, list):
        raise TypeError("'records' must be a list of metric entries")

    return records


def plot_histogram(data: Iterable[float], title: str, xlabel: str, output_path: Path) -> None:
    plt.figure(figsize=(8, 5))
    plt.hist(data, bins=50, color="#1f77b4", alpha=0.85, edgecolor="black")
    plt.title(title)
    plt.xlabel(xlabel)
    plt.ylabel("Count")
    plt.grid(True, linestyle="--", alpha=0.4)
    plt.tight_layout()
    plt.savefig(output_path, dpi=150)
    plt.close()
    print(f"Wrote plot: {output_path}")


def summary(label: str, data: List[float]) -> None:
    data_sorted = sorted(data)
    try:
        q = quantiles(data_sorted, n=100, method="inclusive")
        p50 = q[49]
        p90 = q[89]
        p99 = q[98]
    except (ValueError, IndexError):
        p50 = p90 = p99 = data_sorted[-1]

    print(f"{label} -> count={len(data_sorted)} mean={mean(data_sorted):.3f} ms p50={p50:.3f} ms p90={p90:.3f} ms p99={p99:.3f} ms")


if __name__ == "__main__":
    main()
