#!/usr/bin/env python3
"""OpenAtlas end-to-end browser tests (Playwright + Chromium).

Exercises the real compiled OpenAtlas executable in both local mode (launch
token -> loopback UI -> search/filter/sort/favorite/pagination/sync UI -> safe
shutdown) and server mode (login -> UI -> logout -> login again).

Usage:
  python tests/e2e/run_e2e.py --exe <path/to/openatlas.exe> --out <evidence-dir> [--work <temp-dir>]

All screenshots, raw logs and a JSON result file are written to --out.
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
import tempfile
import time
import urllib.error
import urllib.request
from pathlib import Path

from playwright.sync_api import sync_playwright, TimeoutError as PWTimeoutError

RESULTS: list[dict] = []
SCREENSHOTS: list[str] = []
CONSOLE_ERRORS: list[str] = []
CONSOLE_HTTP_NOTES: list[str] = []
PAGE_ERRORS: list[str] = []
FIRST_SCREEN_MS: float | None = None


def check(name: str, ok: bool, detail: str = "") -> bool:
    RESULTS.append({"name": name, "ok": bool(ok), "detail": detail})
    mark = "PASS" if ok else "FAIL"
    print(f"[{mark}] {name}" + (f" — {detail}" if detail else ""), flush=True)
    return bool(ok)


def free_port() -> int:
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


def http_status(url: str, method: str = "GET") -> int:
    req = urllib.request.Request(url, method=method)
    try:
        with urllib.request.urlopen(req, timeout=3) as resp:
            return resp.status
    except urllib.error.HTTPError as e:
        return e.code
    except Exception:
        return 0


def wait_http(url: str, want: int = 200, timeout: float = 15.0) -> bool:
    deadline = time.time() + timeout
    while time.time() < deadline:
        if http_status(url) == want:
            return True
        time.sleep(0.15)
    return False


def wait_runtime(data_dir: Path, timeout: float = 30.0) -> dict:
    path = data_dir / "runtime.json"
    deadline = time.time() + timeout
    while time.time() < deadline:
        if path.exists():
            try:
                data = json.loads(path.read_text(encoding="utf-8"))
                base = data.get("url") or data.get("base_url")
                if base:
                    data["url"] = base
                    return data
            except Exception:
                pass
        time.sleep(0.15)
    raise RuntimeError(f"runtime.json not found in {data_dir}")


def reopen_login_url(runtime: dict) -> str:
    """Ask the already-running local instance for a fresh one-time login URL,
    using the control token from runtime.json (same flow as a second launch)."""
    req = urllib.request.Request(
        runtime["base_url"].rstrip("/") + "/api/app/reopen",
        method="POST",
        headers={"X-OpenAtlas-Control": runtime["control_token"]},
    )
    with urllib.request.urlopen(req, timeout=5) as resp:
        data = json.loads(resp.read().decode("utf-8"))
    login_path = data.get("login_url", "")
    if not login_path.startswith("/auth/local?token="):
        raise RuntimeError("reopen returned invalid login_url")
    return runtime["base_url"].rstrip("/") + login_path


def wait_file(path: Path, timeout: float = 10.0) -> bool:
    deadline = time.time() + timeout
    while time.time() < deadline:
        if path.exists():
            return True
        time.sleep(0.1)
    return False


def api_json(page, path: str, method: str = "GET", headers: dict | None = None, body: str | None = None):
    return page.evaluate(
        """async ({path, method, headers, body}) => {
            const r = await fetch(path, {method, headers: headers || {}, body: body || undefined, credentials: 'same-origin'});
            const text = await r.text();
            let data = null; try { data = JSON.parse(text); } catch (e) {}
            return {status: r.status, data};
        }""",
        {"path": path, "method": method, "headers": headers or {}, "body": body},
    )


def card_ids(page) -> list[str]:
    return page.eval_on_selector_all(".repo-card[data-repo-id]", "els => els.map(e => e.getAttribute('data-repo-id'))")


def wait_cards(page, minimum: int = 1, timeout: float = 15000):
    page.wait_for_function(
        "(n) => document.querySelectorAll('.repo-card[data-repo-id]').length >= n",
        arg=minimum,
        timeout=timeout,
    )


def wait_settled(page, timeout: float = 15000):
    """Wait until the list is no longer refreshing and skeleton gone."""
    page.wait_for_function(
        """() => !document.querySelector('.repo-grid.is-refreshing') &&
                 !document.querySelector('.skeleton-card') &&
                 (document.querySelector('.repo-card[data-repo-id]') || document.querySelector('.empty-state'))""",
        timeout=timeout,
    )


def launch_browser(pw):
    """Launch headless Chromium, preferring Playwright's managed build and falling
    back to any locally installed build under ms-playwright (version drift)."""
    try:
        return pw.chromium.launch(headless=True)
    except Exception:
        root = Path(os.environ.get("LOCALAPPDATA", str(Path.home()))) / "ms-playwright"
        candidates = sorted(root.glob("chromium_headless_shell-*/**/chrome-headless-shell.exe")) + sorted(root.glob("chromium-*/**/chrome.exe"))
        if not candidates:
            raise
        return pw.chromium.launch(headless=True, executable_path=str(candidates[-1]))


def shot(page, out: Path, name: str):
    dest = out / "screenshots" / name
    dest.parent.mkdir(parents=True, exist_ok=True)
    page.screenshot(path=str(dest), full_page=False)
    SCREENSHOTS.append(f"screenshots/{name}")


def attach_error_listeners(page, label: str):
    def on_console(msg):
        if msg.type == "error":
            text = msg.text
            # Browser-generated log lines for non-2xx HTTP responses that some
            # checks intentionally trigger (401/403/404/405) are not JS errors.
            if text.startswith("Failed to load resource: the server responded with a status of"):
                CONSOLE_HTTP_NOTES.append(f"[{label}] {text}")
                return
            CONSOLE_ERRORS.append(f"[{label}] {text}")

    def on_pageerror(err):
        PAGE_ERRORS.append(f"[{label}] {err}")

    page.on("console", on_console)
    page.on("pageerror", on_pageerror)


def parse_total(text: str) -> int:
    import re
    m = re.search(r"共\s*([\d,]+)\s*个项目", text)
    return int(m.group(1).replace(",", "")) if m else -1


def run_local(exe: Path, out: Path, work: Path, pw) -> None:
    print("\n=== LOCAL MODE ===", flush=True)
    data_dir = work / "local_data"
    if data_dir.exists():
        shutil.rmtree(data_dir)
    data_dir.mkdir(parents=True)
    log_path = out / "local_stdout.log"
    with open(log_path, "wb") as logf:
        proc = subprocess.Popen(
            [str(exe), "local", "--data-dir", str(data_dir), "--port", "-1", "--no-browser", "--no-tray", "--no-scheduler"],
            stdout=logf, stderr=subprocess.STDOUT, cwd=str(work),
        )
    runtime = wait_runtime(data_dir)
    url = runtime["url"]
    login_url = reopen_login_url(runtime)
    check("local.runtime.url_loopback", url.startswith("http://127.0.0.1:"), url)
    check("local.runtime.file_created", (data_dir / "runtime.json").exists())
    check("local.runtime.control_token_not_logged", "control_token" not in (data_dir / "logs" / "openatlas.log").read_text(encoding="utf-8", errors="replace") if (data_dir / "logs" / "openatlas.log").exists() else True)

    browser = None
    try:
        browser = launch_browser(pw)
        context = browser.new_context(viewport={"width": 1440, "height": 1000}, locale="zh-CN")
        page = context.new_page()
        global FIRST_SCREEN_MS
        attach_error_listeners(page, "local")
        t_screen = time.perf_counter()
        page.goto(login_url, wait_until="domcontentloaded")
        page.wait_for_selector("[data-testid=search-input]", timeout=20000)
        FIRST_SCREEN_MS = round((time.perf_counter() - t_screen) * 1000, 1)
        check("local.ui.first_screen_interactive_under_2s", FIRST_SCREEN_MS <= 2000, f"{FIRST_SCREEN_MS}ms")
        wait_cards(page, 1)
        wait_settled(page)
        check("local.auth.redirect_to_app", "/" in page.url or page.url.rstrip("/") == url.rstrip("/"), page.url)
        check("local.auth.token_removed_from_url", "token=" not in page.url, page.url)

        meta = api_json(page, "/api/meta")["data"]
        check("local.meta.mode", meta.get("mode") == "local", str(meta.get("mode")))
        check("local.meta.seed_loaded", meta.get("total_repos", 0) >= 300, f"total_repos={meta.get('total_repos')}")
        check("local.meta.features", meta.get("features", {}).get("local_shutdown") is True, str(meta.get("features")))
        check("local.meta.version", str(meta.get("version", "")).startswith("1.0.0"), str(meta.get("version")))

        summary = page.inner_text(".results-summary")
        total = parse_total(summary)
        api_default = api_json(page, "/api/repos?page=1&page_size=24")["data"]
        # Default list view excludes archived repos, so its total is <= meta.total_repos.
        check("local.ui.summary_total", total == api_default.get("total") and 0 < total <= meta.get("total_repos"), f"summary={summary!r} parsed={total} api_total={api_default.get('total')} meta={meta.get('total_repos')}")
        ids_p1 = card_ids(page)
        check("local.ui.page_size_24", len(ids_p1) == 24, f"cards={len(ids_p1)}")

        first = page.locator(".repo-card[data-repo-id]").first
        title = first.locator("a.repo-title")
        href = title.get_attribute("href") or ""
        target = title.get_attribute("target") or ""
        rel = title.get_attribute("rel") or ""
        check("local.card.github_link", href.startswith("https://github.com/") and target == "_blank" and "noopener" in rel, f"{href} target={target} rel={rel}")
        gh_btn = first.locator("a.github-btn")
        check("local.card.github_button", (gh_btn.get_attribute("href") or "").startswith("https://github.com/"), gh_btn.get_attribute("href") or "")
        check("local.card.has_description", len(first.locator(".repo-desc").inner_text().strip()) > 0)
        check("local.ui.shutdown_button_visible", page.locator("[data-testid=shutdown-button]").is_visible())
        check("local.ui.logout_button_hidden", page.locator("[data-testid=logout-button]").count() == 0)
        check("local.ui.footer_mode", "仅本机可访问" in page.inner_text(".footer"), page.inner_text(".footer-meta"))
        shot(page, out, "01_local_home.png")

        # --- Search ---
        search = page.locator("[data-testid=search-input]")
        with page.expect_response(lambda r: "/api/repos" in r.url and "q=mcp" in r.url, timeout=10000) as resp_info:
            search.fill("mcp")
            search.press("Enter")
        resp = resp_info.value
        check("local.search.api_ok", resp.status == 200, f"status={resp.status}")
        wait_settled(page)
        wait_cards(page, 1)
        summary2 = page.inner_text(".results-summary")
        total2 = parse_total(summary2)
        api_search = api_json(page, "/api/repos?q=mcp&page=1&page_size=24")["data"]
        check("local.search.filters_results", 0 < total2 <= total, f"search_total={total2} all_total={total}")
        check("local.search.api_matches_ui", api_search.get("total") == total2, f"api={api_search.get('total')} ui={total2}")
        check("local.search.url_synced", "q=mcp" in page.url, page.url)
        body_text = page.inner_text("body").lower()
        check("local.search.contains_mcp", "mcp" in body_text)
        shot(page, out, "02_local_search.png")

        # --- Resource type filter ---
        with page.expect_response(lambda r: "/api/repos" in r.url and "resource_type=mcp" in r.url, timeout=10000) as resp_info2:
            page.select_option("[data-testid=filter-resource-type]", "mcp")
        check("local.filter.api_ok", resp_info2.value.status == 200)
        wait_settled(page)
        wait_cards(page, 1)
        badge_count = page.locator(".repo-card .badge-type.type-mcp").count()
        all_cards = page.locator(".repo-card[data-repo-id]").count()
        check("local.filter.resource_type_mcp", badge_count == all_cards and all_cards > 0, f"mcp_badges={badge_count} cards={all_cards}")
        check("local.filter.url_has_resource_type", "resource_type=mcp" in page.url, page.url)
        shot(page, out, "03_local_filter.png")

        # --- Reset filters ---
        with page.expect_response(lambda r: "/api/repos" in r.url, timeout=10000):
            page.click(".reset-btn")
        wait_settled(page)
        wait_cards(page, 1)
        check("local.reset.url_cleared", "resource_type=" not in page.url and "q=" not in page.url, page.url)
        check("local.reset.cards_restored", len(card_ids(page)) == 24, f"cards={len(card_ids(page))}")

        # --- Sort by stars ---
        with page.expect_response(lambda r: "/api/repos" in r.url and "sort=stars" in r.url, timeout=10000) as sort_resp:
            page.select_option("[data-testid=sort-select]", "stars")
        check("local.sort.api_ok", sort_resp.value.status == 200)
        wait_settled(page)
        check("local.sort.url_synced", "sort=stars" in page.url, page.url)
        api_sorted = api_json(page, "/api/repos?sort=stars&page=1&page_size=24")["data"]
        stars = [r.get("stars", 0) for r in api_sorted.get("items", [])]
        check("local.sort.descending", stars == sorted(stars, reverse=True) and len(stars) > 0, f"first5={stars[:5]}")
        # reset sort back to relevance through the UI
        with page.expect_response(lambda r: "/api/repos" in r.url, timeout=10000):
            page.select_option("[data-testid=sort-select]", "relevance")
        wait_settled(page)

        # --- Favorite toggle + filter + persistence across reload ---
        target_card = page.locator(".repo-card[data-repo-id]").first
        fav_id = target_card.get_attribute("data-repo-id")
        fav_name = target_card.get_attribute("data-full-name")
        before_fav_count = api_json(page, "/api/meta")["data"]["favorite_count"]
        with page.expect_response(lambda r: f"/api/repos/{fav_id}/favorite" in r.url and r.request.method == "PUT", timeout=10000) as fav_resp:
            target_card.locator(".fav-btn").click()
        fav_status = fav_resp.value.status
        wait_settled(page)
        check("local.favorite.put_ok", fav_status == 200, f"status={fav_status} id={fav_id} name={fav_name}")
        page.wait_for_function("() => document.querySelector('.repo-card[data-repo-id] .fav-btn')?.getAttribute('aria-pressed') === 'true'", timeout=5000)
        check("local.favorite.button_active", page.locator(".repo-card[data-repo-id]").first.locator(".fav-btn").inner_text().strip() == "已收藏")
        after_meta = api_json(page, "/api/meta")["data"]
        check("local.favorite.meta_count", after_meta["favorite_count"] == before_fav_count + 1, f"{before_fav_count} -> {after_meta['favorite_count']}")

        with page.expect_response(lambda r: "/api/repos" in r.url and "favorite=1" in r.url, timeout=10000) as fav_filter_resp:
            page.click("[data-testid=favorite-filter]")
        check("local.favorite.filter_api_ok", fav_filter_resp.value.status == 200)
        wait_settled(page)
        wait_cards(page, 1)
        fav_ids = card_ids(page)
        fav_active = page.locator(".repo-card[data-repo-id] .fav-btn[aria-pressed=true]").count()
        check("local.favorite.filter_shows_only_fav", fav_id in fav_ids and fav_active == len(fav_ids), f"ids={fav_ids[:5]} active={fav_active}")
        check("local.favorite.url_synced", "favorite=1" in page.url, page.url)
        shot(page, out, "04_local_favorite.png")

        page.reload(wait_until="domcontentloaded")
        page.wait_for_selector("[data-testid=search-input]", timeout=15000)
        wait_settled(page)
        wait_cards(page, 1)
        check("local.favorite.persist_after_reload", fav_id in card_ids(page) and page.locator(f".repo-card[data-repo-id='{fav_id}'] .fav-btn").get_attribute("aria-pressed") == "true", f"fav_id={fav_id}")
        check("local.favorite.url_restored", "favorite=1" in page.url, page.url)
        # leave favorite filter
        with page.expect_response(lambda r: "/api/repos" in r.url, timeout=10000):
            page.click("[data-testid=favorite-filter]")
        wait_settled(page)

        # --- Pagination ---
        p1_ids = card_ids(page)
        with page.expect_response(lambda r: "/api/repos" in r.url and "page=2" in r.url, timeout=10000) as page_resp:
            page.click(".pagination .page-btn:has-text('下一页')")
        check("local.pagination.api_ok", page_resp.value.status == 200)
        wait_settled(page)
        wait_cards(page, 1)
        p2_ids = card_ids(page)
        check("local.pagination.page2_differs", len(p2_ids) > 0 and p2_ids[0] not in p1_ids, f"p1={p1_ids[0]} p2={p2_ids[0]}")
        check("local.pagination.url_synced", "page=2" in page.url, page.url)
        # back to page 1
        with page.expect_response(lambda r: "/api/repos" in r.url, timeout=10000):
            page.click(".pagination .page-btn:has-text('上一页')")
        wait_settled(page)

        # --- XSS safety: search payload must not execute or render as HTML ---
        payload = "<img src=x onerror=window.__xss=1>"
        with page.expect_response(lambda r: "/api/repos" in r.url and "q=" in r.url, timeout=10000):
            search.fill(payload)
            search.press("Enter")
        wait_settled(page)
        page.wait_for_timeout(300)
        xss_flag = page.evaluate("() => window.__xss === undefined")
        xss_img = page.locator("img[src='x']").count()
        check("local.security.no_xss_execution", bool(xss_flag) and xss_img == 0, f"flag_undefined={xss_flag} img={xss_img}")
        page.evaluate("() => document.querySelector('.search-clear')?.click()")
        wait_settled(page)
        wait_cards(page, 1)

        # --- Sync UI via deterministic network interception (no real GitHub calls) ---
        sync_state = {"started": False, "polls": 0, "post_calls": 0}

        def handle_sync(route):
            req = route.request
            if req.method == "POST":
                sync_state["post_calls"] += 1
                sync_state["started"] = True
                route.fulfill(status=202, content_type="application/json", body=json.dumps({"started": True, "run_id": 777, "message": "sync started"}))
            else:
                route.continue_()

        def handle_status(route):
            if not sync_state["started"]:
                route.fulfill(status=200, content_type="application/json", body=json.dumps({"running": False, "run": None, "last_success": None}))
                return
            sync_state["polls"] += 1
            if sync_state["polls"] == 1:
                run = {"id": 777, "status": "running", "run_id": 777, "queries_total": 10, "queries_done": 4, "repos_new": 0, "repos_upserted": 10, "error_message": ""}
                body = {"running": True, "run": run, "last_success": None}
            else:
                run = {"id": 777, "status": "success", "run_id": 777, "queries_total": 10, "queries_done": 10, "repos_new": 12, "repos_upserted": 40, "error_message": "", "finished_at": "2026-12-24T12:00:00Z"}
                body = {"running": False, "run": run, "last_success": run}
            route.fulfill(status=200, content_type="application/json", body=json.dumps(body))

        page.route("**/api/sync", handle_sync)
        page.route("**/api/sync/status", handle_status)
        page.click("[data-testid=sync-button]")
        try:
            page.wait_for_selector(".toast:has-text('已开始同步 GitHub 项目')", timeout=5000)
            started_toast = True
        except PWTimeoutError:
            started_toast = False
        check("local.sync.start_toast", started_toast and sync_state["post_calls"] == 1, f"post_calls={sync_state['post_calls']}")
        try:
            page.wait_for_selector(".toast:has-text('同步完成：新增 12 个，更新 40 个')", timeout=8000)
            done_toast = True
        except PWTimeoutError:
            done_toast = False
        check("local.sync.complete_toast", done_toast, f"polls={sync_state['polls']}")
        check("local.sync.button_re_enabled", page.locator("[data-testid=sync-button]").is_enabled())
        shot(page, out, "05_local_sync_ui.png")
        page.unroute("**/api/sync")
        page.unroute("**/api/sync/status")
        # toast may auto-dismiss; no need to wait

        # --- Safe shutdown via UI ---
        port = int(url.rsplit(":", 1)[1].split("/")[0])
        page.click("[data-testid=shutdown-button]")
        page.wait_for_selector(".modal-card[role=dialog]", timeout=3000)
        check("local.shutdown.confirm_dialog", "退出 OpenAtlas" in page.inner_text(".modal-card"))
        page.click(".modal-card .danger-btn")
        page.wait_for_selector(".shutdown-screen", timeout=5000)
        page.wait_for_function("() => document.body.innerText.includes('OpenAtlas 已安全退出')", timeout=5000)
        check("local.shutdown.screen_shown", "OpenAtlas 已安全退出" in page.inner_text("body"))
        shot(page, out, "06_local_shutdown.png")
        try:
            rc = proc.wait(timeout=10)
        except subprocess.TimeoutExpired:
            proc.kill()
            rc = -999
        check("local.shutdown.process_exit_zero", rc == 0, f"exit_code={rc}")
        check("local.shutdown.runtime_removed", not (data_dir / "runtime.json").exists())
        check("local.shutdown.port_closed", http_status(f"http://127.0.0.1:{port}/api/health") == 0)

        app_log = data_dir / "logs" / "openatlas.log"
        log_text = app_log.read_text(encoding="utf-8", errors="replace") if app_log.exists() else ""
        check("local.logs.shutdown_reason_recorded", "reason=web" in log_text, "log contains reason=web" if "reason=web" in log_text else log_text[-400:])
        check("local.logs.no_launch_token", "token=" not in log_text.lower(), f"launch_token_leaked={'token=' in log_text.lower()}")
        check("local.logs.bootstrap_seed_logged", "bootstrap seed loaded" in log_text)
        # keep a copy of the app log as evidence (contains no secrets)
        if app_log.exists():
            shutil.copyfile(app_log, out / "local_app.log")
    finally:
        try:
            if proc.poll() is None:
                proc.kill()
        except Exception:
            pass
        if browser is not None:
            browser.close()


def run_server(exe: Path, out: Path, work: Path, pw) -> None:
    print("\n=== SERVER MODE ===", flush=True)
    data_dir = work / "server_data"
    if data_dir.exists():
        shutil.rmtree(data_dir)
    data_dir.mkdir(parents=True)
    # Ephemeral per-run credential: no test password is stored in the repository.
    password = secrets.token_urlsafe(24) + "-Aa1!"
    env = os.environ.copy()
    env["OPENATLAS_PASSWORD"] = password
    cp = subprocess.run(
        [str(exe), "passwd", "--data-dir", str(data_dir), "--username", "admin"],
        env=env, capture_output=True, text=True, timeout=60,
    )
    auth_file = data_dir / "auth.json"
    check("server.passwd.exit_zero", cp.returncode == 0, f"rc={cp.returncode} stderr={cp.stderr.strip()[:200]}")
    check("server.passwd.auth_json_created", auth_file.exists())
    if auth_file.exists():
        raw = auth_file.read_text(encoding="utf-8", errors="replace")
        auth = json.loads(raw)
        check("server.passwd.no_plaintext", password not in raw and auth.get("password_hash", auth.get("hash", "")).startswith("$argon2id$"), f"keys={sorted(auth.keys())}")
    # stdout must not echo the password
    check("server.passwd.no_password_echo", password not in (cp.stdout + cp.stderr))

    # Console exe (or GUI exe): server mode writes logs to <data>/logs and stays in foreground.
    port = free_port()
    env2 = os.environ.copy()
    env2["OPENATLAS_COOKIE_SECURE"] = "false"
    env2["OPENATLAS_ALLOWED_HOSTS"] = "127.0.0.1,localhost"
    for k in ("GITHUB_TOKEN", "GH_TOKEN", "OPENATLAS_TRUST_PROXY"):
        env2.pop(k, None)
    log_path = out / "server_stdout.log"
    with open(log_path, "wb") as logf:
        proc = subprocess.Popen(
            [str(exe), "serve", "--data-dir", str(data_dir), "--listen", f"127.0.0.1:{port}", "--no-scheduler"],
            stdout=logf, stderr=subprocess.STDOUT, cwd=str(work), env=env2,
        )
    base = f"http://127.0.0.1:{port}"
    ok_health = wait_http(base + "/api/health", timeout=20)
    check("server.health_ok", ok_health, base + "/api/health")
    if not ok_health:
        proc.kill()
        return

    browser = None
    try:
        browser = launch_browser(pw)
        context = browser.new_context(viewport={"width": 1440, "height": 1000}, locale="zh-CN")
        page = context.new_page()
        attach_error_listeners(page, "server")
        page.goto(base + "/", wait_until="domcontentloaded")
        page.wait_for_selector("#login-title", timeout=15000)
        check("server.ui.login_page_shown", "登录 OpenAtlas" in page.inner_text("#login-title"))
        shot(page, out, "07_server_login.png")

        # wrong password -> generic error
        page.fill("#login-username", "admin")
        page.fill("#login-password", "definitely-wrong-password")
        with page.expect_response(lambda r: "/api/auth/login" in r.url, timeout=10000) as bad_resp:
            page.click(".auth-form button[type=submit]")
        check("server.login.wrong_status_401", bad_resp.value.status == 401, f"status={bad_resp.value.status}")
        page.wait_for_selector(".form-error", timeout=5000)
        err_text = page.inner_text(".form-error")
        check("server.login.wrong_generic_message", err_text == "用户名或密码错误", err_text)
        shot(page, out, "08_server_login_error.png")

        # correct password -> app
        page.fill("#login-password", password)
        with page.expect_response(lambda r: "/api/auth/login" in r.url, timeout=10000) as ok_resp:
            page.click(".auth-form button[type=submit]")
        check("server.login.success_status_200", ok_resp.value.status == 200, f"status={ok_resp.value.status}")
        page.wait_for_selector("[data-testid=search-input]", timeout=15000)
        wait_settled(page)
        wait_cards(page, 1)
        meta = api_json(page, "/api/meta")["data"]
        check("server.meta.mode", meta.get("mode") == "server", str(meta.get("mode")))
        check("server.meta.local_shutdown_false", meta.get("features", {}).get("local_shutdown") is False, str(meta.get("features")))
        check("server.ui.shutdown_hidden", page.locator("[data-testid=shutdown-button]").count() == 0)
        check("server.ui.logout_visible", page.locator("[data-testid=logout-button]").is_visible())
        check("server.ui.footer_mode", "服务器模式" in page.inner_text(".footer"), page.inner_text(".footer-meta"))
        check("server.ui.seed_cards_loaded", page.locator(".repo-card[data-repo-id]").count() > 0, f"cards={page.locator('.repo-card[data-repo-id]').count()}")
        shot(page, out, "09_server_home.png")

        # session + csrf: privileged endpoints must require CSRF header
        sess = api_json(page, "/api/auth/session")["data"]
        csrf = sess.get("csrf_token", "") if isinstance(sess, dict) else ""
        check("server.session.csrf_present", bool(csrf), f"session_keys={sorted(sess.keys()) if isinstance(sess, dict) else sess}")
        no_csrf = api_json(page, "/api/app/shutdown", method="POST")
        check("server.shutdown_api_forbidden", no_csrf["status"] == 403, f"status={no_csrf['status']}")
        with_csrf = api_json(page, "/api/app/shutdown", method="POST", headers={"X-CSRF-Token": csrf})
        check("server.shutdown_forbidden_even_with_csrf", with_csrf["status"] == 403, f"status={with_csrf['status']} body={with_csrf['data']}")
        local_auth_status = http_status(base + "/auth/local?token=abc")
        check("server.auth_local_route_404", local_auth_status == 404, f"status={local_auth_status}")
        local_api_post = api_json(page, "/api/auth/local", method="POST", headers={"Content-Type": "application/json"}, body=json.dumps({"token": "abc"}))
        check("server.auth_local_api_404", local_api_post["status"] == 404, f"status={local_api_post['status']}")
        check("server.still_alive_after_shutdown_attempt", http_status(base + "/api/health") == 200)

        # favorite works with CSRF header (API-level) and UI reflects
        repos = api_json(page, "/api/repos?page=1&page_size=1")["data"]
        first_item = repos["items"][0] if repos.get("items") else None
        if first_item:
            r = api_json(page, f"/api/repos/{first_item['id']}/favorite", method="PUT", headers={"X-CSRF-Token": csrf, "Content-Type": "application/json"}, body=json.dumps({"favorite": True}))
            check("server.favorite.put_with_csrf", r["status"] == 200 and r["data"].get("is_favorite") is True, f"status={r['status']} data={r['data']}")
        else:
            check("server.favorite.put_with_csrf", False, "no repos returned")

        # logout via UI -> back to login; reload stays logged out
        page.click("[data-testid=logout-button]")
        page.wait_for_selector(".modal-card[role=dialog]", timeout=3000)
        page.click(".modal-card .primary-btn")
        page.wait_for_selector("#login-title", timeout=10000)
        check("server.logout.returns_to_login", "登录 OpenAtlas" in page.inner_text("#login-title"))
        page.reload(wait_until="domcontentloaded")
        page.wait_for_selector("#login-title", timeout=10000)
        check("server.logout.session_invalid_after_reload", page.locator("#login-title").is_visible())
        shot(page, out, "10_server_logged_out.png")

        # login again works
        page.fill("#login-username", "admin")
        page.fill("#login-password", password)
        with page.expect_response(lambda r: "/api/auth/login" in r.url, timeout=10000) as relogin:
            page.click(".auth-form button[type=submit]")
        check("server.login.relogin_ok", relogin.value.status == 200)
        page.wait_for_selector("[data-testid=search-input]", timeout=15000)
        wait_settled(page)
        wait_cards(page, 1)

        # log checks while process is still up
        log_text = "\n".join(p.read_text(encoding="utf-8", errors="replace") for p in (data_dir / "logs").glob("*.log")) if (data_dir / "logs").exists() else ""
        check("server.logs.no_plaintext_password", password not in log_text and password not in log_path.read_text(errors="replace"))
        check("server.logs.no_cookie_or_token", "oa_session=" not in log_text and "csrf" not in log_text.lower())
    finally:
        try:
            proc.terminate()
            try:
                proc.wait(timeout=5)
            except subprocess.TimeoutExpired:
                proc.kill()
        except Exception:
            pass
        if browser is not None:
            browser.close()


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--exe", required=True)
    ap.add_argument("--out", required=True)
    ap.add_argument("--work", default="")
    ap.add_argument("--only", choices=["local", "server"], default="")
    args = ap.parse_args()
    exe = Path(args.exe).resolve()
    out = Path(args.out).resolve()
    out.mkdir(parents=True, exist_ok=True)
    work = Path(args.work).resolve() if args.work else Path(tempfile.mkdtemp(prefix="openatlas_e2e_"))
    work.mkdir(parents=True, exist_ok=True)
    started = time.time()
    with sync_playwright() as pw:
        if args.only in ("", "local"):
            run_local(exe, out, work, pw)
        if args.only in ("", "server"):
            run_server(exe, out, work, pw)
    # console errors from intentional error cases: track separately; any is suspicious
    result = {
        "suite": "openatlas-e2e",
        "exe": str(exe),
        "exe_sha256": __import__("hashlib").sha256(exe.read_bytes()).hexdigest(),
        "started_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(started)),
        "duration_sec": round(time.time() - started, 2),
        "browser": "Playwright Chromium (headless)",
        "first_screen_ms": FIRST_SCREEN_MS,
        "total": len(RESULTS),
        "passed": sum(1 for r in RESULTS if r["ok"]),
        "failed": sum(1 for r in RESULTS if not r["ok"]),
        "checks": RESULTS,
        "screenshots": SCREENSHOTS,
        "console_errors": CONSOLE_ERRORS,
        "console_http_status_notes": CONSOLE_HTTP_NOTES,
        "page_errors": PAGE_ERRORS,
    }
    (out / "e2e_result.json").write_text(json.dumps(result, ensure_ascii=False, indent=2), encoding="utf-8")
    failed = [r for r in RESULTS if not r["ok"]]
    print(f"\nE2E total={result['total']} passed={result['passed']} failed={result['failed']} duration={result['duration_sec']}s", flush=True)
    if CONSOLE_ERRORS or PAGE_ERRORS:
        print("console/page errors:", CONSOLE_ERRORS, PAGE_ERRORS, flush=True)
    return 0 if not failed and not CONSOLE_ERRORS and not PAGE_ERRORS else 1


if __name__ == "__main__":
    sys.exit(main())