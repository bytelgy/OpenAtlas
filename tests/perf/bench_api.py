#!/usr/bin/env python3
"""OpenAtlas performance & resource-usage benchmark.

Starts the real OpenAtlas executable in local mode against a prepared data
directory (see scripts/perfseed, 25,000 synthetic repositories) and measures
API latency percentiles, mixed concurrent throughput, startup time, RSS and
on-disk footprint.

Usage:
  python tests/perf/bench_api.py --exe <openatlas.exe> --data-dir <dir> --out <evidence-dir>
"""
from __future__ import annotations

import argparse
import json
import os
import platform
import shutil
import socket
import statistics
import subprocess
import sys
import threading
import time
import urllib.parse
import urllib.request
from pathlib import Path

import httpx
import psutil

RESULTS: dict = {}


def free_port() -> int:
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


def pct(values: list[float], p: float) -> float:
    if not values:
        return float("nan")
    ordered = sorted(values)
    k = max(0, min(len(ordered) - 1, int(round((p / 100.0) * (len(ordered) - 1)))))
    return ordered[k]


def summarize(samples_ms: list[float]) -> dict:
    return {
        "n": len(samples_ms),
        "min_ms": round(min(samples_ms), 3),
        "mean_ms": round(statistics.fmean(samples_ms), 3),
        "p50_ms": round(pct(samples_ms, 50), 3),
        "p95_ms": round(pct(samples_ms, 95), 3),
        "p99_ms": round(pct(samples_ms, 99), 3),
        "max_ms": round(max(samples_ms), 3),
    }


def wait_runtime(data_dir: Path, proc: subprocess.Popen, timeout: float = 30.0) -> tuple[dict, float]:
    t0 = time.perf_counter()
    path = data_dir / "runtime.json"
    deadline = time.time() + timeout
    while time.time() < deadline:
        if proc.poll() is not None:
            raise RuntimeError(f"process exited early rc={proc.returncode}")
        if path.exists():
            try:
                data = json.loads(path.read_text(encoding="utf-8"))
                if data.get("url") or data.get("base_url"):
                    data["url"] = data.get("url") or data.get("base_url")
                    return data, (time.perf_counter() - t0) * 1000
            except Exception:
                pass
        time.sleep(0.02)
    raise RuntimeError("timeout waiting runtime.json")


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--exe", required=True)
    ap.add_argument("--data-dir", required=True)
    ap.add_argument("--out", required=True)
    ap.add_argument("--iterations", type=int, default=80)
    ap.add_argument("--threads", type=int, default=4)
    ap.add_argument("--per-thread", type=int, default=40)
    args = ap.parse_args()
    exe = Path(args.exe).resolve()
    out = Path(args.out).resolve()
    out.mkdir(parents=True, exist_ok=True)
    src = Path(args.data_dir).resolve()

    run_dir = out.parent / "perf_run_data"
    if run_dir.exists():
        shutil.rmtree(run_dir)
    shutil.copytree(src, run_dir)
    before_files = {p.name: p.stat().st_size for p in run_dir.glob("*") if p.is_file()}

    logf = open(out / "perf_stdout.log", "wb")
    proc = subprocess.Popen(
        [str(exe), "local", "--data-dir", str(run_dir), "--port", "-1", "--no-browser", "--no-tray", "--no-scheduler"],
        stdout=logf, stderr=subprocess.STDOUT,
    )
    client: httpx.Client | None = None
    try:
        runtime, startup_ms = wait_runtime(run_dir, proc)
        base = runtime["url"].rstrip("/")
        port = int(base.rsplit(":", 1)[1].split("/")[0])
        # Obtain a fresh one-time launch URL via the local reopen endpoint
        # (same flow as a second launch/tray reopen), then exchange it for a cookie.
        req = urllib.request.Request(
            base + "/api/app/reopen", method="POST",
            headers={"X-OpenAtlas-Control": runtime["control_token"]},
        )
        with urllib.request.urlopen(req, timeout=5) as resp:
            login_path = json.loads(resp.read().decode("utf-8")).get("login_url", "")
        client = httpx.Client(base_url=base, follow_redirects=False, timeout=30.0)
        r = client.get(login_path)
        if r.status_code != 302:
            raise RuntimeError(f"token exchange failed status={r.status_code}")
        ps = psutil.Process(proc.pid)
        rss_after_start = ps.memory_info().rss
        cpu_after_start = sum(ps.cpu_times()[:2])

        first = client.get("/api/repos?page=1&page_size=24")
        first.raise_for_status()
        first_data = first.json()
        repo_id = first_data["items"][0]["id"]
        total_all = first_data["total"]

        # Endpoint catalogue: name -> (path, p95 threshold ms)
        endpoints: list[tuple[str, str, float]] = [
            ("health", "/api/health", 50.0),
            ("meta", "/api/meta", 50.0),
            ("list_default", "/api/repos?page=1&page_size=24", 100.0),
            ("list_page50", "/api/repos?page=50&page_size=24&sort=stars", 100.0),
            ("search_fts_single", "/api/repos?q=mcp&page=1&page_size=24", 100.0),
            ("search_fts_and", "/api/repos?q=kubernetes+docker&page=1&page_size=24", 100.0),
            ("search_fts_phrase", "/api/repos?q=" + urllib.parse.quote("model context protocol") + "&page=1&page_size=24", 100.0),
            ("search_fts_cjk", "/api/repos?q=" + urllib.parse.quote("机器人") + "&page=1&page_size=24", 100.0),
            ("search_like_short", "/api/repos?q=ai&page=1&page_size=24", 150.0),
            ("filter_category_sort", "/api/repos?category=ai&sort=stars&page=2&page_size=24", 100.0),
            ("filter_updated_stars", "/api/repos?updated_days=30&min_stars=1000&sort=pushed&page=1&page_size=24", 100.0),
            ("favorite_filter_empty", "/api/repos?favorite=1&page=1&page_size=24", 100.0),
            ("repo_detail", f"/api/repos/{repo_id}", 50.0),
        ]

        latencies: dict[str, dict] = {}
        search_totals: dict[str, int] = {}
        for name, path, threshold in endpoints:
            # warmup
            for _ in range(5):
                w = client.get(path)
                w.raise_for_status()
            samples: list[float] = []
            for _ in range(args.iterations):
                t0 = time.perf_counter_ns()
                resp = client.get(path)
                dt = (time.perf_counter_ns() - t0) / 1e6
                if resp.status_code != 200:
                    raise RuntimeError(f"{name} status={resp.status_code}")
                samples.append(dt)
            s = summarize(samples)
            s["threshold_p95_ms"] = threshold
            s["pass"] = s["p95_ms"] <= threshold
            latencies[name] = s
            if name.startswith("search_"):
                search_totals[name] = resp.json().get("total", -1)
            print(f"{name:24s} p50={s['p50_ms']:7.2f}ms p95={s['p95_ms']:7.2f}ms p99={s['p99_ms']:7.2f}ms pass={s['pass']}", flush=True)

        # Mixed concurrent load (search + browse + detail)
        mix_paths = [
            "/api/repos?page=1&page_size=24",
            "/api/repos?q=mcp&page=1&page_size=24",
            "/api/repos?category=ai&sort=stars&page=2&page_size=24",
            "/api/repos?q=ai&page=1&page_size=24",
            f"/api/repos/{repo_id}",
            "/api/meta",
        ]
        cookies = dict(client.cookies)
        thread_lat: list[float] = []
        errors: list[str] = []
        lock = threading.Lock()
        barrier = threading.Barrier(args.threads)

        def worker(tid: int):
            c = httpx.Client(base_url=base, cookies=cookies, timeout=30.0)
            local: list[float] = []
            barrier.wait()
            for i in range(args.per_thread):
                path = mix_paths[(tid + i) % len(mix_paths)]
                t0 = time.perf_counter_ns()
                try:
                    resp = c.get(path)
                    dt = (time.perf_counter_ns() - t0) / 1e6
                    if resp.status_code != 200:
                        with lock:
                            errors.append(f"{path} -> {resp.status_code}")
                    else:
                        local.append(dt)
                except Exception as e:  # noqa: BLE001
                    with lock:
                        errors.append(f"{path} -> {e!r}")
            c.close()
            with lock:
                thread_lat.extend(local)

        threads = [threading.Thread(target=worker, args=(i,)) for i in range(args.threads)]
        t0 = time.perf_counter()
        for t in threads:
            t.start()
        for t in threads:
            t.join()
        wall = time.perf_counter() - t0
        total_requests = args.threads * args.per_thread
        conc = summarize(thread_lat)
        conc.update({
            "threads": args.threads,
            "requests_total": total_requests,
            "errors": len(errors),
            "wall_sec": round(wall, 3),
            "qps": round(len(thread_lat) / wall, 1) if wall > 0 else 0,
            "sample_errors": errors[:5],
            "pass": len(errors) == 0 and conc["p95_ms"] <= 400.0,
        })
        print(f"concurrent {args.threads}x{args.per_thread} qps={conc['qps']} p95={conc['p95_ms']}ms errors={len(errors)} pass={conc['pass']}", flush=True)

        # Resource snapshot
        ps = psutil.Process(proc.pid)
        rss = ps.memory_info().rss
        cpu = sum(ps.cpu_times()[:2])
        db_main = (run_dir / "openatlas.db").stat().st_size
        db_wal = (run_dir / "openatlas.db-wal").stat().st_size if (run_dir / "openatlas.db-wal").exists() else 0
        db_shm = (run_dir / "openatlas.db-shm").stat().st_size if (run_dir / "openatlas.db-shm").exists() else 0
        log_bytes = sum(p.stat().st_size for p in (run_dir / "logs").glob("*")) if (run_dir / "logs").exists() else 0
        vm = psutil.virtual_memory()

        meta_json = client.get("/api/meta").json()
        thresholds = {
            "startup_ms_max": 1500,
            "idle_rss_mb_max": 120,
            "browse_rss_mb_max": 200,
            "p95_default_ms": 100,
            "p95_search_ms": 100,
            "p95_short_like_ms": 150,
            "p95_concurrent_4clients_ms": 400,
            "qps_min": 15,
        }
        checks = {
            "startup_within_1_5s": startup_ms <= thresholds["startup_ms_max"],
            "idle_rss_within_120mb": rss_after_start / (1024 * 1024) <= thresholds["idle_rss_mb_max"],
            "browse_rss_within_200mb": rss / (1024 * 1024) <= thresholds["browse_rss_mb_max"],
            "all_latency_thresholds_pass": all(v["pass"] for v in latencies.values()),
            "concurrent_pass": conc["pass"],
            "concurrent_zero_errors": conc["errors"] == 0,
            "concurrent_qps_min": conc["qps"] >= thresholds["qps_min"],
            "db_footprint_under_soft_limit": (db_main + db_wal) < 700 * 1024 * 1024,
        }
        result = {
            "suite": "openatlas-perf",
            "exe": str(exe),
            "exe_sha256": __import__("hashlib").sha256(exe.read_bytes()).hexdigest(),
            "started_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
            "environment": {
                "os": platform.platform(),
                "cpu": platform.processor(),
                "logical_cpus": os.cpu_count(),
                "total_ram_gb": round(vm.total / (1024 ** 3), 1),
                "python": platform.python_version(),
            },
            "dataset": {
                "repos_total_in_db": meta_json.get("total_repos", -1),
                "default_list_total": total_all,
                "db_main_bytes_before": before_files.get("openatlas.db", 0),
                "db_wal_bytes_before": before_files.get("openatlas.db-wal", 0),
            },
            "startup": {
                "runtime_ready_ms": round(startup_ms, 1),
                "rss_after_start_mb": round(rss_after_start / (1024 * 1024), 1),
            },
            "latency_ms": latencies,
            "search_totals": search_totals,
            "concurrent": conc,
            "resources": {
                "rss_mb": round(rss / (1024 * 1024), 1),
                "cpu_seconds_during_bench": round(cpu - cpu_after_start, 2),
                "db_main_bytes": db_main,
                "db_wal_bytes": db_wal,
                "db_shm_bytes": db_shm,
                "db_total_bytes": db_main + db_wal,
                "log_bytes": log_bytes,
                "iterations_per_endpoint": args.iterations,
            },
            "thresholds": thresholds,
            "checks": checks,
            "pass": all(checks.values()),
        }
        (out / "perf_result.json").write_text(json.dumps(result, ensure_ascii=False, indent=2), encoding="utf-8")
        print("CHECKS", json.dumps(checks, ensure_ascii=False), flush=True)
        print(f"startup={startup_ms:.1f}ms rss={rss/1048576:.1f}MB db={db_main/1048576:.1f}MB+wal{db_wal/1048576:.1f}MB", flush=True)
        return 0 if result["pass"] else 1
    finally:
        if client is not None:
            client.close()
        try:
            # ask app to shut down cleanly via token? simply terminate benchmark process
            proc.terminate()
            try:
                proc.wait(timeout=5)
            except subprocess.TimeoutExpired:
                proc.kill()
        except Exception:
            pass
        logf.close()


if __name__ == "__main__":
    sys.exit(main())