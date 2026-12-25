#!/usr/bin/env python3
"""Smoke test: launch the Windows executable with no subcommand (double-click
defaults) and verify it starts local mode, serves the UI, and shuts down cleanly.

Usage: python tests/e2e/smoke_noargs.py --exe OpenAtlas.exe --out result.json
"""
import argparse
import json
import shutil
import subprocess
import sys
import time
import urllib.request
from pathlib import Path

import httpx


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--exe", required=True)
    ap.add_argument("--out", required=True)
    ap.add_argument("--work", default="")
    args = ap.parse_args()
    exe = Path(args.exe).resolve()
    out = Path(args.out).resolve()
    out.parent.mkdir(parents=True, exist_ok=True)
    work = Path(args.work).resolve() if args.work else out.parent / "smoke_noargs_data"
    if work.exists():
        shutil.rmtree(work)
    work.mkdir(parents=True)
    t0 = time.perf_counter()
    proc = subprocess.Popen([str(exe), "--data-dir", str(work), "--port", "-1", "--no-browser", "--no-tray", "--no-scheduler"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    checks = {}
    try:
        rt = work / "runtime.json"
        deadline = time.time() + 30
        while time.time() < deadline and not rt.exists():
            time.sleep(0.05)
        startup_ms = (time.perf_counter() - t0) * 1000
        checks["runtime_created"] = rt.exists()
        data = json.loads(rt.read_text(encoding="utf-8")) if rt.exists() else {}
        base = data.get("url") or data.get("base_url", "")
        checks["loopback_url"] = base.startswith("http://127.0.0.1:")
        # Obtain a one-time launch URL through the local reopen endpoint,
        # exactly like a second launch/tray reopen.
        login_url = ""
        if base and data.get("control_token"):
            req = urllib.request.Request(
                base.rstrip("/") + "/api/app/reopen", method="POST",
                headers={"X-OpenAtlas-Control": data["control_token"]},
            )
            with urllib.request.urlopen(req, timeout=5) as resp:
                login_url = json.loads(resp.read().decode("utf-8")).get("login_url", "")
        checks["reopen_login_url"] = login_url.startswith("/auth/local?token=")
        c = httpx.Client(base_url=base, follow_redirects=False, timeout=10)
        r = c.get(login_url) if login_url else None
        checks["token_exchange_302"] = r is not None and r.status_code == 302
        r = c.get("/api/meta")
        checks["meta_local"] = r.status_code == 200 and r.json().get("mode") == "local"
        checks["seed_populated"] = r.status_code == 200 and r.json().get("total_repos", 0) >= 300
        r = c.get("/api/auth/session")
        csrf = r.json().get("csrf_token", "")
        r = c.post("/api/app/shutdown", headers={"X-CSRF-Token": csrf})
        checks["shutdown_202"] = r.status_code == 202
        rc = proc.wait(timeout=10)
        checks["exit_zero"] = rc == 0
        checks["runtime_removed"] = not rt.exists()
        result = {"exe": str(exe), "startup_ms": round(startup_ms, 1), "checks": checks, "pass": all(checks.values())}
        out.write_text(json.dumps(result, ensure_ascii=False, indent=2), encoding="utf-8")
        print(json.dumps(result, ensure_ascii=False))
        return 0 if result["pass"] else 1
    finally:
        if proc.poll() is None:
            proc.kill()


if __name__ == "__main__":
    sys.exit(main())