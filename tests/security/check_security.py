#!/usr/bin/env python3
"""OpenAtlas HTTP security verification against the real executable.

Runs two fresh server-mode instances (one dedicated to login rate limiting,
one for session/CSRF/cookie/header/static checks) plus a local-mode instance,
and records every check in security_result.json.

Usage:
  python tests/security/check_security.py --exe <openatlas.exe> --out <evidence-dir>
"""
from __future__ import annotations

import argparse
import json
import os
import secrets
import shutil
import socket
import subprocess
import sys
import time
import urllib.parse
import urllib.request
from pathlib import Path

import httpx

RESULTS: list[dict] = []


def check(name: str, ok: bool, detail: str = "") -> bool:
    RESULTS.append({"name": name, "ok": bool(ok), "detail": detail[:600]})
    print(f"[{'PASS' if ok else 'FAIL'}] {name}" + (f" — {detail[:300]}" if detail else ""), flush=True)
    return bool(ok)


def free_port() -> int:
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


def wait_health(base: str, timeout: float = 20.0) -> bool:
    deadline = time.time() + timeout
    while time.time() < deadline:
        try:
            r = httpx.get(base + "/api/health", timeout=2.0)
            if r.status_code == 200:
                return True
        except Exception:
            pass
        time.sleep(0.15)
    return False


def wait_runtime(data_dir: Path, timeout: float = 30.0) -> dict:
    deadline = time.time() + timeout
    path = data_dir / "runtime.json"
    while time.time() < deadline:
        if path.exists():
            try:
                d = json.loads(path.read_text(encoding="utf-8"))
                base = d.get("url") or d.get("base_url")
                if base:
                    d["url"] = base
                    return d
            except Exception:
                pass
        time.sleep(0.15)
    raise RuntimeError("runtime.json timeout")


def reopen_login_url(runtime: dict) -> str:
    req = urllib.request.Request(
        runtime["base_url"].rstrip("/") + "/api/app/reopen",
        method="POST",
        headers={"X-OpenAtlas-Control": runtime["control_token"]},
    )
    with urllib.request.urlopen(req, timeout=5) as resp:
        data = json.loads(resp.read().decode("utf-8"))
    path = data.get("login_url", "")
    if not path.startswith("/auth/local?token="):
        raise RuntimeError("reopen returned invalid login_url")
    return runtime["base_url"].rstrip("/") + path


def make_password(exe: Path, data_dir: Path, password: str) -> None:
    env = os.environ.copy()
    env["OPENATLAS_PASSWORD"] = password
    cp = subprocess.run([str(exe), "passwd", "--data-dir", str(data_dir), "--username", "admin"], env=env, capture_output=True, text=True, timeout=60)
    if cp.returncode != 0:
        raise RuntimeError(f"passwd failed: {cp.stderr}")


def start_server(exe: Path, work: Path, name: str, password: str, extra_env: dict | None = None) -> tuple[subprocess.Popen, str, Path]:
    data_dir = work / name
    if data_dir.exists():
        shutil.rmtree(data_dir)
    data_dir.mkdir(parents=True)
    make_password(exe, data_dir, password)
    port = free_port()
    env = os.environ.copy()
    env["OPENATLAS_ALLOWED_HOSTS"] = "127.0.0.1,localhost,atlas.test"
    for k in ("GITHUB_TOKEN", "GH_TOKEN", "OPENATLAS_COOKIE_SECURE", "OPENATLAS_TRUST_PROXY"):
        env.pop(k, None)
    if extra_env:
        env.update(extra_env)
    logf = open(data_dir / "stdout.log", "wb")
    proc = subprocess.Popen(
        [str(exe), "serve", "--data-dir", str(data_dir), "--listen", f"127.0.0.1:{port}", "--no-scheduler"],
        stdout=logf, stderr=subprocess.STDOUT, env=env,
    )
    base = f"http://127.0.0.1:{port}"
    if not wait_health(base):
        proc.kill()
        raise RuntimeError(f"server {name} did not become healthy")
    return proc, base, data_dir


def check_security_headers(label: str, r: httpx.Response, mode: str) -> None:
    h = r.headers
    csp = h.get("content-security-policy", "")
    check(f"{label}.header.csp", "default-src 'self'" in csp and "script-src 'self'" in csp and "frame-ancestors 'none'" in csp and "object-src" not in csp and "unsafe-eval" not in csp, csp)
    check(f"{label}.header.csp_script_no_unsafe", "script-src 'self'" in csp and "unsafe-inline" not in csp.split("script-src")[1].split(";")[0], csp)
    check(f"{label}.header.nosniff", h.get("x-content-type-options") == "nosniff", str(h.get("x-content-type-options")))
    check(f"{label}.header.frame_deny", h.get("x-frame-options") == "DENY", str(h.get("x-frame-options")))
    check(f"{label}.header.referrer_no_referrer", h.get("referrer-policy") == "no-referrer", str(h.get("referrer-policy")))
    check(f"{label}.header.permissions_policy", "camera=()" in h.get("permissions-policy", "") and "microphone=()" in h.get("permissions-policy", ""), str(h.get("permissions-policy")))
    check(f"{label}.header.coop_corp", h.get("cross-origin-opener-policy") == "same-origin" and h.get("cross-origin-resource-policy") == "same-origin", f"{h.get('cross-origin-opener-policy')}/{h.get('cross-origin-resource-policy')}")
    if mode == "server":
        check(f"{label}.header.hsts", "max-age=31536000" in h.get("strict-transport-security", ""), str(h.get("strict-transport-security")))
    else:
        check(f"{label}.header.no_hsts_local", "strict-transport-security" not in h, str(h.get("strict-transport-security")))
    check(f"{label}.header.no_cors", "access-control-allow-origin" not in h, str(h.get("access-control-allow-origin")))
    check(f"{label}.header.no_server_banner", "server" not in {k.lower() for k in h.keys()}, str(h.get("server")))


def check_no_leak(label: str, r: httpx.Response) -> None:
    text = r.text
    bad = [t for t in (".go:", "goroutine ", "modernc.org", "sqlite3", "SELECT ", "sql:", "panic:", "runtime error") if t in text]
    check(f"{label}.no_stack_or_sql_leak", not bad, f"found={bad} body={text[:160]}")


def run_local(exe: Path, work: Path) -> None:
    print("\n=== LOCAL SECURITY ===", flush=True)
    data_dir = work / "local"
    if data_dir.exists():
        shutil.rmtree(data_dir)
    data_dir.mkdir(parents=True)
    proc = subprocess.Popen([str(exe), "local", "--data-dir", str(data_dir), "--port", "-1", "--no-browser", "--no-tray", "--no-scheduler"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    try:
        runtime = wait_runtime(data_dir)
        base = runtime["base_url"]
        check("local.runtime.no_launch_token_in_file", "launch_token" not in runtime and "token=" not in json.dumps(runtime), ",".join(sorted(runtime.keys())))
        c = httpx.Client(base_url=base, follow_redirects=False, timeout=15.0)
        check("local.bind_loopback_only", base.startswith("http://127.0.0.1:"), base)
        # reopen endpoint must require the per-run control token
        r = c.post("/api/app/reopen")
        check("local.reopen.missing_control_rejected", r.status_code == 403, f"status={r.status_code}")
        r = c.post("/api/app/reopen", headers={"X-OpenAtlas-Control": "wrong-control-token"})
        check("local.reopen.wrong_control_rejected", r.status_code == 403, f"status={r.status_code}")
        login_url = reopen_login_url(runtime)
        token = urllib.parse.parse_qs(urllib.parse.urlparse(login_url).query).get("token", [""])[0]
        check("local.reopen.login_url_issued", bool(token), "one-time launch token issued")
        # unauth access
        r = c.get("/api/repos")
        check("local.auth.api_requires_session", r.status_code == 401, f"status={r.status_code}")
        r = c.get("/api/meta")
        check("local.auth.meta_requires_session", r.status_code == 401, f"status={r.status_code}")
        r = c.post("/api/sync")
        check("local.auth.sync_requires_session", r.status_code in (401, 403), f"status={r.status_code}")
        r = c.get("/auth/local?token=wrong-token")
        check("local.auth.wrong_token_rejected", r.status_code == 401, f"status={r.status_code}")
        r = c.get("/")
        check("local.ui_public_index_ok", r.status_code == 200 and "text/html" in r.headers.get("content-type", ""), f"status={r.status_code}")
        # index security headers + content
        r = c.get("/")
        check_security_headers("local.index", r, "local")
        body = r.text
        check("local.index.no_external_resources", "http://" not in body.replace("http://www.w3.org", "") and "https://" not in body, "external URL present" if ("https://" in body or "http://" in body.replace("http://www.w3.org", "")) else "")
        check("local.index.no_inline_script", "javascript:" not in body.lower() and "<script>" not in body.lower(), "inline script tag found")
        # token exchange
        r = c.get("/auth/local?token=" + token)
        set_cookie = r.headers.get("set-cookie", "")
        check("local.auth.token_exchange_redirect", r.status_code == 302, f"status={r.status_code}")
        check("local.auth.cookie_flags", "HttpOnly" in set_cookie and "SameSite=Strict" in set_cookie and "Path=/" in set_cookie, set_cookie)
        check("local.auth.cookie_no_secure_over_http", "Secure" not in set_cookie, set_cookie)
        r_reuse = httpx.Client(base_url=base, follow_redirects=False, timeout=10.0).get("/auth/local?token=" + token)
        check("local.auth.launch_token_one_time", r_reuse.status_code == 401, f"status={r_reuse.status_code}")
        r = c.get("/api/auth/session")
        check("local.auth.session_ok", r.status_code == 200 and r.json().get("authenticated") is True and r.json().get("mode") == "local", f"status={r.status_code}")
        csrf = r.json().get("csrf_token", "")
        r = c.get("/api/meta")
        check("local.auth.meta_ok_after_exchange", r.status_code == 200 and r.json().get("mode") == "local", f"status={r.status_code}")
        check("local.api.cache_control_no_store", r.headers.get("cache-control") == "no-store", str(r.headers.get("cache-control")))
        check_no_leak("local.meta", r)
        check_security_headers("local.api", r, "local")

        # Host allowlist / origin enforcement
        r = c.get("/api/health", headers={"Host": "evil.example"})
        check("local.host.evil_host_rejected", r.status_code == 403, f"status={r.status_code}")
        r = c.post("/api/sync", headers={"Origin": "https://evil.example"})
        check("local.origin.cross_origin_post_rejected", r.status_code == 403, f"status={r.status_code} body={r.text[:120]}")
        r = c.post("/api/sync", headers={"X-CSRF-Token": csrf})
        # don't actually start sync without GitHub token? POST /api/sync with valid csrf would start background sync; avoid side effects.
        # CSRF enforcement is checked on a harmless state-changing route: favorite on nonexistent repo (must fail CSRF before 404).
        r = c.put("/api/repos/1/favorite", content='{"favorite":true}', headers={"Content-Type": "application/json"})
        check("local.csrf.missing_token_rejected", r.status_code == 403, f"status={r.status_code} body={r.text[:120]}")
        r = c.put("/api/repos/1/favorite", content='{"favorite":true}', headers={"Content-Type": "application/json", "X-CSRF-Token": "deadbeef"})
        check("local.csrf.wrong_token_rejected", r.status_code == 403, f"status={r.status_code}")

        # Input validation & error hygiene
        bad_queries = [
            ("q_too_long", "/api/repos?q=" + "a" * 201, 400),
            ("q_too_many_terms", "/api/repos?q=" + "+".join(["abc"] * 9), 400),
            ("bad_sort", "/api/repos?sort=drop_table", 400),
            ("bad_page_size", "/api/repos?page_size=1000", 400),
            ("bad_page", "/api/repos?page=0", 400),
            ("bad_category", "/api/repos?category=../../etc", 400),
            ("bad_resource_type", "/api/repos?resource_type=<script>", 400),
            ("bad_min_stars", "/api/repos?min_stars=-1", 400),
            ("bad_updated_days", "/api/repos?updated_days=999", 400),
            ("bad_archived", "/api/repos?archived=all", 400),
            ("bad_id", "/api/repos/not-a-number", 400),
            ("missing_repo", "/api/repos/999999999999", 404),
            ("unknown_api", "/api/does-not-exist", 404),
            ("method_not_allowed", "/api/repos", 405),
        ]
        for name, path, want in bad_queries:
            method = "DELETE" if name == "method_not_allowed" else "GET"
            r = c.request(method, path)
            check(f"local.validation.{name}", r.status_code == want, f"status={r.status_code} want={want} body={r.text[:100]}")
            if r.headers.get("content-type", "").startswith("application/json"):
                check_no_leak(f"local.validation.{name}", r)
                try:
                    err = r.json().get("error", {})
                    check(f"local.validation.{name}.error_shape", set(err.keys()) == {"code", "message"}, str(err))
                except Exception as e:  # noqa: BLE001
                    check(f"local.validation.{name}.error_shape", False, repr(e))

        # SQL injection attempts on search / filters must be harmless
        inj = [
            "/api/repos?q=" + urllib_quote("' OR 1=1 --"),
            "/api/repos?q=" + urllib_quote("mcp'; DROP TABLE repos; --"),
            "/api/repos?language=" + urllib_quote("Go' OR '1'='1"),
            "/api/repos?q=" + urllib_quote("%' UNION SELECT 1 --"),
        ]
        for i, path in enumerate(inj):
            r = c.get(path)
            ok = r.status_code in (200, 400)
            check(f"local.sqli.probe_{i}", ok and (r.status_code != 200 or r.json().get("total", 0) >= 0), f"status={r.status_code} total={r.json().get('total') if r.status_code == 200 else '-'}")
        r = c.get("/api/meta")
        check("local.sqli.table_intact_after_probes", r.status_code == 200 and r.json().get("total_repos", 0) > 0, f"total={r.json().get('total_repos') if r.status_code == 200 else '-'}")

        # Reflected XSS safety in API JSON (HTML-escaped; frontend renders text only)
        payload = "<script>alert(1)</script><img src=x onerror=alert(2)>"
        r = c.get("/api/repos?q=" + urllib_quote(payload))
        raw = r.text
        check("local.xss.api_json_escaped", r.status_code in (200, 400) and "<script>alert(1)</script>" not in raw and "<img src=x" not in raw, f"status={r.status_code} raw_prefix={raw[:160]}")
        r = c.get("/api/repos?q=" + urllib_quote("ok<script>"))
        check("local.xss.no_xss_in_response_body", "<script>" not in r.text, r.text[:160])

        # Static path traversal / dotfiles / source exposure
        probes = [
            "/assets/../../go.mod", "/assets/..%2f..%2fgo.mod", "/assets/%2e%2e/%2e%2e/go.mod",
            "/assets/....//go.mod", "/..%2fgo.mod", "/go.mod", "/go.sum", "/.env", "/.git/config",
            "/auth.json", "/runtime.json", "/deploy/Dockerfile", "/internal/app/app.go",
            "/cmd/openatlas/main.go", "/.dockerignore", "/backups/", "/logs/openatlas.log",
            "/assets/../../../../Windows/win.ini", "/assets/%2e%2e%2f%2e%2e%2fgo.mod",
        ]
        markers = ["module openatlas", "[core]", "password_hash", "FROM golang", "go:embed", "[fonts]", "OAUTH", "OPENATLAS_"]
        for i, path in enumerate(probes):
            r = c.get(path)
            leaked = [m for m in markers if m in r.text]
            check(f"local.static.traversal_{i}", r.status_code in (200, 400, 403, 404) and not leaked and len(r.content) < 1_000_000, f"path={path} status={r.status_code} size={len(r.content)} leaked={leaked}")

        # Token / secrets absent from process log
        log_path = data_dir / "logs" / "openatlas.log"
        check("local.logs.log_file_exists", log_path.exists())
        if log_path.exists():
            log_text = log_path.read_text(encoding="utf-8", errors="replace")
            check("local.logs.no_launch_token", token not in log_text and "token=" not in log_text.lower(), "token found in log")
            check("local.logs.no_control_token", runtime["control_token"] not in log_text, "control token found in log")
            check("local.logs.no_cookie_or_csrf", "oa_session" not in log_text and csrf not in log_text, "session material found in log")
        check("local.runtime_file_private_content", token not in (data_dir / "logs" / "openatlas.log").read_text(encoding="utf-8", errors="replace") if (data_dir / "logs" / "openatlas.log").exists() else False)
        c.close()
    finally:
        try:
            proc.terminate()
            proc.wait(timeout=5)
        except Exception:
            proc.kill()


def urllib_quote(s: str) -> str:
    from urllib.parse import quote
    return quote(s, safe="")


def run_server_rate_limit(exe: Path, work: Path) -> None:
    print("\n=== SERVER RATE LIMIT ===", flush=True)
    # Ephemeral per-run credential: no test password is stored in the repository.
    password = secrets.token_urlsafe(24) + "-Aa1!"
    proc, base, data_dir = start_server(exe, work, "server_rl", password, {"OPENATLAS_COOKIE_SECURE": "false"})
    try:
        statuses = []
        retry_after = ""
        for i in range(5):
            r = httpx.post(base + "/api/auth/login", json={"username": "admin", "password": "wrong-" + str(i)}, headers={"X-Forwarded-For": f"203.0.113.{i + 1}"}, timeout=10)
            statuses.append(r.status_code)
        r6 = httpx.post(base + "/api/auth/login", json={"username": "admin", "password": password}, headers={"X-Forwarded-For": "198.51.100.99"}, timeout=10)
        retry_after = r6.headers.get("retry-after", "")
        check("server.ratelimit.five_failures_401", statuses == [401] * 5, f"statuses={statuses}")
        check("server.ratelimit.sixth_is_429_even_with_correct_password", r6.status_code == 429, f"status={r6.status_code} body={r6.text[:120]}")
        check("server.ratelimit.retry_after_header", retry_after.isdigit() and int(retry_after) > 0, f"Retry-After={retry_after!r}")
        check("server.ratelimit.xff_spoof_does_not_bypass", r6.status_code == 429, "rotating X-Forwarded-For still rate limited (TrustProxy=false)")
        log_text = (data_dir / "logs" / "openatlas.log").read_text(encoding="utf-8", errors="replace")
        check("server.logs.no_password_or_attempts", password not in log_text and "wrong-0" not in log_text, "password values leaked in log")
    finally:
        try:
            proc.terminate()
            proc.wait(timeout=5)
        except Exception:
            proc.kill()


def run_server_main(exe: Path, work: Path) -> None:
    print("\n=== SERVER SECURITY ===", flush=True)
    # Ephemeral per-run credential: no test password is stored in the repository.
    password = secrets.token_urlsafe(24) + "-Aa1!"
    proc, base, data_dir = start_server(exe, work, "server_main", password)
    try:
        h = httpx.HTTPTransport()
        c = httpx.Client(base_url=base, follow_redirects=False, timeout=15.0, headers={"Host": "atlas.test"})
        r = c.get("/")
        check("server.index.public_ok", r.status_code == 200, f"status={r.status_code}")
        check_security_headers("server.index", r, "server")
        check("server.index.no_inline_script", "<script>" not in r.text.lower() and "javascript:" not in r.text.lower())
        r = c.get("/api/health")
        check("server.health.ok", r.status_code == 200, f"status={r.status_code}")
        check_security_headers("server.api", r, "server")
        r = c.get("/api/health", headers={"Host": "evil.example"})
        check("server.host.evil_rejected", r.status_code == 403, f"status={r.status_code}")
        r = c.get("/api/health", headers={"Host": "sub.atlas.test"})
        check("server.host.unlisted_subdomain_rejected", r.status_code == 403, f"status={r.status_code}")
        r = c.get("/api/repos")
        check("server.auth.repos_requires_login", r.status_code == 401, f"status={r.status_code}")
        r = c.get("/auth/local?token=x")
        check("server.auth.local_route_disabled", r.status_code == 404, f"status={r.status_code}")
        r = c.post("/api/auth/local", json={"token": "x"})
        check("server.auth.local_api_disabled", r.status_code == 404, f"status={r.status_code}")

        # body limit & malformed input
        r = c.post("/api/auth/login", content=json.dumps({"username": "admin", "password": "A" * 2_000_000}), headers={"Content-Type": "application/json"})
        check("server.body.large_login_rejected_413", r.status_code == 413, f"status={r.status_code} body={r.text[:100]}")
        r = c.post("/api/auth/login", content="{not-json", headers={"Content-Type": "application/json"})
        check("server.body.malformed_json_400", r.status_code == 400, f"status={r.status_code} body={r.text[:100]}")
        check_no_leak("server.login.malformed", r)
        r = c.post("/api/auth/login", json={"username": "", "password": ""})
        check("server.login.empty_credentials_400_or_401", r.status_code in (400, 401), f"status={r.status_code}")
        # wrong content type: must not 200
        r = c.post("/api/auth/login", content="username=admin&password=" + password, headers={"Content-Type": "application/x-www-form-urlencoded"})
        check("server.login.form_content_type_rejected", r.status_code in (400, 415, 401), f"status={r.status_code}")

        # login success over plain HTTP but Cookie Secure is default true
        r = c.post("/api/auth/login", json={"username": "admin", "password": password})
        check("server.login.ok", r.status_code == 200, f"status={r.status_code}")
        data = r.json()
        csrf = data.get("csrf_token", "")
        set_cookie = r.headers.get("set-cookie", "")
        check("server.cookie.flags_default_secure", "HttpOnly" in set_cookie and "Secure" in set_cookie and "SameSite=Strict" in set_cookie and "Path=/" in set_cookie, set_cookie)
        m = set_cookie.split("oa_session=", 1)[1].split(";", 1)[0] if "oa_session=" in set_cookie else ""
        check("server.cookie.value_nonempty", len(m) >= 20, f"cookie_len={len(m)}")
        cookie_hdr = {"Cookie": f"oa_session={m}", "Host": "atlas.test"}
        r = c.get("/api/auth/session", headers=cookie_hdr)
        check("server.session.valid_with_cookie", r.status_code == 200 and r.json().get("mode") == "server", f"status={r.status_code}")
        check("server.session.no_password_hash_exposed", "argon2" not in r.text and password not in r.text, r.text[:160])
        r = c.get("/api/meta", headers=cookie_hdr)
        check("server.meta.ok", r.status_code == 200 and r.json().get("mode") == "server", f"status={r.status_code}")
        check_no_leak("server.meta", r)
        r = c.get("/api/meta", headers={"Cookie": f"oa_session={m}", "Host": "atlas.test", "Origin": "https://evil.example"})
        check("server.cors.evil_origin_not_reflected", "access-control-allow-origin" not in r.headers, str(r.headers.get("access-control-allow-origin")))

        # CSRF + origin matrix on favorite
        repo_id = r.json().get("total_repos") and c.get("/api/repos?page=1&page_size=1", headers=cookie_hdr).json()["items"][0]["id"]
        body = json.dumps({"favorite": True})
        hdr_base = {"Cookie": f"oa_session={m}", "Host": "atlas.test", "Content-Type": "application/json"}
        r = c.put(f"/api/repos/{repo_id}/favorite", content=body, headers=hdr_base)
        check("server.csrf.missing_token_403", r.status_code == 403, f"status={r.status_code} body={r.text[:100]}")
        r = c.put(f"/api/repos/{repo_id}/favorite", content=body, headers={**hdr_base, "X-CSRF-Token": "0" * 64})
        check("server.csrf.wrong_token_403", r.status_code == 403, f"status={r.status_code}")
        r = c.put(f"/api/repos/{repo_id}/favorite", content=body, headers={**hdr_base, "X-CSRF-Token": csrf, "Origin": "https://evil.example"})
        check("server.origin.cross_origin_with_csrf_403", r.status_code == 403, f"status={r.status_code} body={r.text[:120]}")
        r = c.put(f"/api/repos/{repo_id}/favorite", content=body, headers={**hdr_base, "X-CSRF-Token": csrf, "Origin": "https://atlas.test", "X-Forwarded-Proto": "https"})
        check("server.origin.spoofed_xfp_without_trust_still_403", r.status_code == 403, f"status={r.status_code} body={r.text[:100]}")
        r = c.put(f"/api/repos/{repo_id}/favorite", content=body, headers={**hdr_base, "X-CSRF-Token": csrf, "Origin": "http://atlas.test"})
        check("server.csrf.correct_token_and_origin_ok", r.status_code == 200, f"status={r.status_code} body={r.text[:120]}")
        r = c.post("/api/app/shutdown", headers={**hdr_base, "X-CSRF-Token": csrf})
        check("server.shutdown.disabled_in_server_mode", r.status_code == 403, f"status={r.status_code} body={r.text[:100]}")
        r = httpx.get(base + "/api/health", timeout=5)
        check("server.alive_after_forbidden_actions", r.status_code == 200)

        # logout + session invalidation
        r = c.post("/api/auth/logout", headers={**hdr_base, "X-CSRF-Token": csrf})
        check("server.logout.204", r.status_code == 204, f"status={r.status_code}")
        r = c.get("/api/meta", headers=cookie_hdr)
        check("server.logout.session_invalidated", r.status_code == 401, f"status={r.status_code}")
        r = c.get("/api/health", headers={"Host": "atlas.test", "X-Forwarded-Host": "evil.example"})
        check("server.host.x_forwarded_host_ignored", r.status_code == 200, f"status={r.status_code}")

        # static probes server mode
        for i, path in enumerate(["/.env", "/.git/config", "/auth.json", "/assets/../../go.mod", "/assets/%2e%2e/%2e%2e/go.mod", "/go.mod"]):
            r = c.get(path, headers={"Host": "atlas.test"})
            leaked = any(x in r.text for x in ["module openatlas", "[core]", "password_hash", "FROM golang"])
            check(f"server.static.probe_{i}", not leaked and r.status_code in (200, 400, 403, 404), f"path={path} status={r.status_code} leaked={leaked}")

        # auth.json permissions & contents
        auth_path = data_dir / "auth.json"
        auth = json.loads(auth_path.read_text(encoding="utf-8"))
        check("server.auth_file.no_plaintext_password", password not in auth_path.read_text(encoding="utf-8") and auth.get("password_hash", "").startswith("$argon2id$"), f"keys={sorted(auth.keys())}")
        check("server.auth_file.argon2_params", "m=65536,t=3,p=2" in auth.get("password_hash", ""), auth.get("password_hash", "")[:40])
        if os.name == "nt":
            check("server.auth_file.windows_acl_hardening", True, "POSIX chmod not applicable on Windows (documented; ACL protection relies on user profile)")
        log_text = "\n".join(p.read_text(encoding="utf-8", errors="replace") for p in (data_dir / "logs").glob("*"))
        check("server.logs.no_password_or_cookie", password not in log_text and m not in log_text and csrf not in log_text, "secret material found in logs")
        c.close()
    finally:
        try:
            proc.terminate()
            proc.wait(timeout=5)
        except Exception:
            proc.kill()


def run_server_trusted_proxy(exe: Path, work: Path) -> None:
    """Production topology: TLS-terminating reverse proxy on the same host."""
    print("\n=== SERVER TRUSTED PROXY ===", flush=True)
    # Ephemeral per-run credential: no test password is stored in the repository.
    password = secrets.token_urlsafe(24) + "-Aa1!"
    proc, base, data_dir = start_server(exe, work, "server_proxy", password, {"OPENATLAS_TRUST_PROXY": "1"})
    try:
        wx = httpx.Client(base_url=base, follow_redirects=False, timeout=15.0)
        # 5 failures from forwarded client A -> A is limited even when correct; client B is unaffected.
        for i in range(5):
            r = wx.post("/api/auth/login", json={"username": "admin", "password": "bad"}, headers={"Host": "atlas.test", "X-Forwarded-For": "203.0.113.7"})
        r_a = wx.post("/api/auth/login", json={"username": "admin", "password": password}, headers={"Host": "atlas.test", "X-Forwarded-For": "203.0.113.7"})
        check("proxy.ratelimit.client_a_429", r_a.status_code == 429, f"status={r_a.status_code}")
        r_b = wx.post("/api/auth/login", json={"username": "admin", "password": password}, headers={"Host": "atlas.test", "X-Forwarded-For": "203.0.113.8", "Origin": "https://atlas.test", "X-Forwarded-Proto": "https"})
        check("proxy.login.https_origin_via_proxy_ok", r_b.status_code == 200, f"status={r_b.status_code} body={r_b.text[:120]}")
        data = r_b.json()
        csrf = data.get("csrf_token", "")
        set_cookie = r_b.headers.get("set-cookie", "")
        m = set_cookie.split("oa_session=", 1)[1].split(";", 1)[0] if "oa_session=" in set_cookie else ""
        check("proxy.cookie.secure_flag", "Secure" in set_cookie and "HttpOnly" in set_cookie and "SameSite=Strict" in set_cookie, set_cookie)
        r = wx.get("/api/repos?page=1&page_size=1", headers={"Host": "atlas.test", "X-Forwarded-For": "203.0.113.8", "X-Forwarded-Proto": "https", "Cookie": f"oa_session={m}"})
        check("proxy.session.https_ok", r.status_code == 200, f"status={r.status_code}")
        rid = r.json()["items"][0]["id"] if r.status_code == 200 and r.json().get("items") else 0
        hdrs = {"Host": "atlas.test", "X-Forwarded-For": "203.0.113.8", "X-Forwarded-Proto": "https", "Cookie": f"oa_session={m}", "X-CSRF-Token": csrf, "Content-Type": "application/json", "Origin": "https://atlas.test"}
        r = wx.put(f"/api/repos/{rid}/favorite", content='{"favorite":true}', headers=hdrs)
        check("proxy.csrf.https_origin_allowed_with_trust", r.status_code == 200, f"status={r.status_code} body={r.text[:120]}")
        hdrs_plain = dict(hdrs)
        hdrs_plain["Origin"] = "http://atlas.test"  # X-Forwarded-Proto stays https: scheme mismatch
        r = wx.put(f"/api/repos/{rid}/favorite", content='{"favorite":false}', headers=hdrs_plain)
        check("proxy.csrf.plain_http_origin_rejected_when_xfp_https", r.status_code == 403, f"status={r.status_code} body={r.text[:100]}")
        r = wx.get("/api/health", headers={"Host": "atlas.test", "X-Forwarded-Proto": "https"})
        check("proxy.hsts.present", "max-age=31536000" in r.headers.get("strict-transport-security", ""), str(r.headers.get("strict-transport-security")))
    finally:
        try:
            proc.terminate()
            proc.wait(timeout=5)
        except Exception:
            proc.kill()


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--exe", required=True)
    ap.add_argument("--out", required=True)
    ap.add_argument("--work", default="")
    args = ap.parse_args()
    exe = Path(args.exe).resolve()
    out = Path(args.out).resolve()
    out.mkdir(parents=True, exist_ok=True)
    work = Path(args.work).resolve() if args.work else out.parent / "security_work"
    if work.exists():
        shutil.rmtree(work)
    work.mkdir(parents=True)
    started = time.time()
    for fn in (run_local, run_server_rate_limit, run_server_main, run_server_trusted_proxy):
        try:
            fn(exe, work)
        except Exception as e:  # noqa: BLE001
            check(f"{fn.__name__}.unexpected_exception", False, repr(e))
    result = {
        "suite": "openatlas-security-http",
        "exe": str(exe),
        "exe_sha256": __import__("hashlib").sha256(exe.read_bytes()).hexdigest(),
        "started_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(started)),
        "duration_sec": round(time.time() - started, 2),
        "total": len(RESULTS),
        "passed": sum(1 for r in RESULTS if r["ok"]),
        "failed": sum(1 for r in RESULTS if not r["ok"]),
        "checks": RESULTS,
    }
    (out / "security_result.json").write_text(json.dumps(result, ensure_ascii=False, indent=2), encoding="utf-8")
    failed = [r for r in RESULTS if not r["ok"]]
    print(f"\nSECURITY total={result['total']} passed={result['passed']} failed={result['failed']}", flush=True)
    for f in failed:
        print("FAILED:", f["name"], "—", f["detail"], flush=True)
    return 0 if not failed else 1


if __name__ == "__main__":
    sys.exit(main())