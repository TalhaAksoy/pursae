#!/usr/bin/env python3
"""Render the README benchmark charts from bench/results/<date>/summary.json.

    python3 bench/charts.py bench/results/<date>/summary.json [--out docs/readme/bench]

Writes three PNGs (2x, dark card) plus the SVG/HTML they were drawn from:
  throughput-dynamic.png   req/s per endpoint: WordPress stock vs Pursae + 6 built-ins vs Pursae (no page cache)
  throughput-cache.png     Pursae Cache req/s per cached page, with WordPress + WP Super Cache for reference
  scaling-and-latency.png  front page req/s from 1 to 128 concurrent requests + p99 at 128 (needs the
                           scaling sweep of run.py; skipped when summary.json has none)

Standard library only; the PNGs are screenshots of the SVG taken by headless Chrome (CHROME=… to
point at a binary). Without Chrome only the SVGs are written.
"""
import argparse
import html
import json
import os
import shutil
import subprocess
import sys
import tempfile

BENCH = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.dirname(BENCH)

BG, GRID, AXIS = "#0d1117", "#21262d", "#30363d"
TEXT, MUTED, DIM = "#f0f3f6", "#8b949e", "#6e7681"
ACCENT, GRAY, DARK = "#00ADD8", "#8b929c", "#3d434c"
SANS = "-apple-system, BlinkMacSystemFont, 'SF Pro Text', 'Segoe UI', Inter, Helvetica, Arial, sans-serif"
MONO = "'SF Mono', ui-monospace, Menlo, Consolas, 'DejaVu Sans Mono', monospace"

ENDPOINTS = [("home", "Front page (/)"), ("single", "Single post"), ("archive", "Category archive"),
             ("search", "Search"), ("rest-posts", "REST /wp/v2/posts"), ("admin-dashboard", "Admin dashboard"),
             ("admin-posts", "Admin posts list"), ("admin-editor", "Block editor")]


# ---------------------------------------------------------------- helpers

def e(s):
    return html.escape(str(s), quote=True)


def num(v):
    """1,743 · 98.5 · 0.40 — the way the wprs charts print values."""
    if v is None:
        return "—"
    if v >= 100:
        return f"{v:,.0f}"
    if v >= 10:
        return f"{v:.1f}".rstrip("0").rstrip(".") if v != int(v) else f"{v:.0f}"
    return f"{v:.2f}"


def ms(v):
    return f"{v:,.0f} ms" if v >= 10 else f"{v:.2f} ms"


def short_k(v):
    return f"{v / 1000:,.0f}k" if v >= 1000 and v % 1000 == 0 else f"{v:,.0f}"


def nice_max(v, ticks=5):
    """Round the axis maximum up to 1/2/2.5/5 × 10^n so the gridlines land on round numbers."""
    if v <= 0:
        return 1, 1
    raw = v / ticks
    mag = 10 ** len(str(int(raw))) / 10 if raw >= 1 else 10 ** -len(str(raw).split(".")[1].lstrip("0"))
    for m in (1, 2, 2.5, 5, 10):
        step = m * mag
        if step * ticks >= v:
            return step * ticks, step
    return v, v / ticks


def text(x, y, s, size=12, fill=TEXT, anchor="start", weight=400, family=SANS, extra=""):
    return (f'<text x="{x:.1f}" y="{y:.1f}" font-family="{family}" font-size="{size}" fill="{fill}" '
            f'text-anchor="{anchor}" font-weight="{weight}" {extra}>{e(s)}</text>')


def rect(x, y, w, h, fill, rx=1.5):
    return f'<rect x="{x:.1f}" y="{y:.1f}" width="{max(w, 0):.1f}" height="{h:.1f}" rx="{rx}" fill="{fill}"/>'


def line(x1, y1, x2, y2, stroke=GRID, width=1):
    return f'<line x1="{x1:.1f}" y1="{y1:.1f}" x2="{x2:.1f}" y2="{y2:.1f}" stroke="{stroke}" stroke-width="{width}"/>'


def header(x, title, subtitle, legend=None):
    out = [text(x, 31, title, 15.5, TEXT, weight=650), text(x, 52, subtitle, 11.5, MUTED)]
    if legend:
        lx = x
        for color, label in legend:
            out.append(rect(lx, 66, 9.5, 9.5, color, 2))
            out.append(text(lx + 15, 75, label, 11.5, MUTED))
            lx += 15 + len(label) * 6.35 + 24
    return out


def card(w, h, body):
    return (f'<svg xmlns="http://www.w3.org/2000/svg" width="{w}" height="{h}" viewBox="0 0 {w} {h}">'
            f'<rect width="{w}" height="{h}" rx="14" fill="{BG}"/>' + "".join(body) + "</svg>")


def get(S, setup, *path):
    v = S.get(setup)
    for p in path:
        if not isinstance(v, dict):
            return None
        v = v.get(p)
    return v


# ---------------------------------------------------------------- chart 1: dynamic throughput

def chart_dynamic(s):
    S, h, p = s["setups"], s["host"], s["params"]
    main, mid, base = "pursae-nocache", "pursae-plugins", "wp-stock"
    rows = []
    for ep, label in ENDPOINTS:
        o = get(S, main, "load", ep, "median", "rps")
        if o is None:
            continue
        rows.append((label, get(S, base, "load", ep, "median", "rps"), get(S, mid, "load", ep, "median", "rps"), o))
    if not rows:
        return None
    rows.sort(key=lambda r: -r[3])
    has_mid = any(r[2] is not None for r in rows)
    W, left, right, top, rh = 860, 152, 650, 96, 38
    H = top + len(rows) * rh + 44
    vmax, step = nice_max(max(max(x or 0 for x in r[1:]) for r in rows))
    sx = lambda v: left + (right - left) * v / vmax  # noqa: E731
    wpv = get(S, base, "versions") or {}
    body = header(18, "Dynamic rendering throughput (requests/sec, higher is better)",
                  f"{content_line(s)} · Twenty Twenty-Five · {p['vus']} concurrent requests · app 2 CPU / 1 GiB · {h.get('cpu', h.get('machine'))}",
                  [(DARK, f"WordPress {wpv.get('wordpress', '')} (PHP {php_label(S, base)})".replace("  ", " "))]
                  + ([(GRAY, "Pursae + 6 built-in plugins")] if has_mid else []) + [(ACCENT, "Pursae (no page cache)")])
    bottom = top + len(rows) * rh
    t = 0
    while t <= vmax + 1e-9:
        body.append(line(sx(t), top - 6, sx(t), bottom, GRID if t else AXIS))
        body.append(text(sx(t), bottom + 22, f"{t:,.0f}", 10.5, MUTED, "middle", family=MONO))
        t += step
    for i, (label, d, g, o) in enumerate(rows):
        y = top + i * rh
        body.append(text(left - 12, y + 18, label, 12.5, TEXT, "end"))
        bars = [(d, DARK)] + ([(g, GRAY)] if has_mid else []) + [(o, ACCENT)]
        bh, gap = (7, 9) if has_mid else (10, 13)
        for j, (v, c) in enumerate(bars):
            if v is not None:
                body.append(rect(left, y + 4 + j * gap, max(sx(v) - left, 2), bh, c))
        vx = right + 16
        body.append(text(vx, y + 12, f"{num(o)}/s", 12, TEXT, weight=700, family=MONO))
        if d:
            body.append(text(vx + 78, y + 12, f"{o / d:.1f}× WP", 12, ACCENT, weight=700, family=MONO))
        body.append(text(vx, y + 27, (f"built-ins {num(g)} · " if has_mid else "") + f"wp {num(d)}", 10.5, MUTED, family=MONO))
    return card(W, H, body), W, H


# ---------------------------------------------------------------- chart 2: page cache throughput

def chart_cache(s):
    S = s["setups"]
    # Pages the page cache serves: clearly faster than without the cache (or the usual three when unknown).
    def is_cached(ep):
        c, n = get(S, "pursae-cache", "load", ep, "median", "rps"), get(S, "pursae-nocache", "load", ep, "median", "rps")
        return c is not None and (c > 5 * n if n else ep in ("home", "single", "archive"))
    cached = [(ep, label) for ep, label in ENDPOINTS if is_cached(ep)]
    rows = []
    for ep, label in cached:
        v = get(S, "pursae-cache", "load", ep, "median", "rps")
        if v is not None:
            d = get(S, "wp-stock", "load", ep, "median", "rps")
            rows.append((label, v, ACCENT, f"{v / d:,.0f}× WP" if d else ""))
    if not rows:
        return None
    rows.sort(key=lambda r: -r[1])
    sc = get(S, "wp-tuned", "load", "home", "median", "rps")
    if sc:
        rows.append(("WP + Super Cache (/)", sc, GRAY, "nginx + PHP, same limits"))
    reqs = errs = 0
    for ep, _ in cached:
        for r in get(S, "pursae-cache", "load", ep, "runs") or []:
            reqs += r.get("requests", 0)
            errs += round(r.get("requests", 0) * max(r.get("failed") or 0, r.get("non200") or 0))
    peak = get(S, "pursae-cache", "mem_peak_mb")
    W, left, right, top, rh = 860, 178, 560, 72, 30
    H = top + len(rows) * rh + 44
    vmax, step = nice_max(max(r[1] for r in rows), 4)
    sx = lambda v: left + (right - left) * v / vmax  # noqa: E731
    sub = ["Pre-rendered pages", "purged automatically on writes"]
    if peak:
        sub.append(f"{peak:,.0f} MiB peak (whole stack)")
    if reqs:
        sub.append(f"{errs:,} errors across {reqs / 1e6:.1f}M requests" if reqs >= 1e6 else f"{errs:,} errors across {reqs:,} requests")
    body = header(18, "Pursae Cache throughput (requests/sec, higher is better)", " · ".join(sub))
    bottom = top + len(rows) * rh
    t = 0
    while t <= vmax + 1e-9:
        body.append(line(sx(t), top - 4, sx(t), bottom, GRID if t else AXIS))
        body.append(text(sx(t), bottom + 22, short_k(t), 10.5, MUTED, "middle", family=MONO))
        t += step
    for i, (label, v, c, note) in enumerate(rows):
        y = top + i * rh
        body.append(text(left - 12, y + 19, label, 12.5, TEXT, "end"))
        body.append(rect(left, y + 7, sx(v) - left, 15, c, 2))
        body.append(text(right + 30, y + 19, f"{num(v)}/s", 12, TEXT, weight=700, family=MONO))
        body.append(text(right + 108, y + 19, note, 11, MUTED, family=MONO))
    return card(W, H, body), W, H


# ---------------------------------------------------------------- chart 3: scaling + p99

LINES = [("wp-stock", "WordPress", DARK, DIM), ("pursae-plugins", "Pursae + built-ins", GRAY, "#c9d1d9"),
         ("pursae-nocache", "Pursae", ACCENT, ACCENT)]
P99 = [("wp-stock", "WordPress"), ("wp-tuned", "WP + Super Cache"), ("pursae-nocache", "Pursae (no page cache)"),
       ("pursae-cache", "Pursae Cache")]


def chart_scaling(s):
    S = s["setups"]
    series = [(k, lab, c, tc, get(S, k, "scaling", "home")) for k, lab, c, tc in LINES]
    series = [x for x in series if x[4]]
    if not series:
        return None
    levels = sorted({int(n) for x in series for n in x[4]})
    top_level = str(levels[-1])
    W, H = 920, 300
    body = header(18, f"Front page throughput ({levels[0]} → {levels[-1]} concurrent requests)",
                  "Dynamic rendering only (requests/sec, higher is better)",
                  [(c, lab) for _, lab, c, _, _ in series])
    pl, pr, pt, pb = 60, 418, 98, 246
    vmax, step = nice_max(max(v["rps"] for x in series for v in x[4].values()), 4)
    sy = lambda v: pb - (pb - pt) * v / vmax  # noqa: E731
    sx = lambda i: pl + (pr - pl) * i / max(len(levels) - 1, 1)  # noqa: E731
    t = 0
    while t <= vmax + 1e-9:
        body.append(line(pl, sy(t), pr, sy(t), GRID))
        body.append(text(pl - 10, sy(t) + 4, f"{t:,.0f}", 10.5, MUTED, "end", family=MONO))
        t += step
    for i, n in enumerate(levels):
        body.append(text(sx(i), pb + 20, str(n), 10.5, MUTED, "middle", family=MONO))
    body.append(text((pl + pr) / 2, pb + 40, "concurrent in-flight requests (zero pause)", 11, MUTED, "middle"))
    ends = []
    for k, lab, c, tc, pts in series:
        xy = [(sx(i), sy(pts[str(n)]["rps"])) for i, n in enumerate(levels) if str(n) in pts]
        body.append(f'<polyline points="{" ".join(f"{x:.1f},{y:.1f}" for x, y in xy)}" fill="none" stroke="{c}" '
                    f'stroke-width="1.8" stroke-linejoin="round"/>')
        body += [f'<circle cx="{x:.1f}" cy="{y:.1f}" r="3.2" fill="{c}"/>' for x, y in xy]
        ends.append([xy[-1][1] - 9, f"{num(pts[top_level]['rps'])}/s" if top_level in pts else "", tc])
    ends.sort(key=lambda z: z[0])
    for i in range(1, len(ends)):  # keep the end labels apart
        ends[i][0] = max(ends[i][0], ends[i - 1][0] + 14)
    for y, lab, tc in ends:
        body.append(text(pr, y, lab, 11, tc, "end", 700, MONO))

    rx = 462
    body.append(line(rx - 18, 18, rx - 18, H - 18, AXIS))
    body += [x.replace('x="18.0"', f'x="{rx}"') for x in
             header(18, f"99th-percentile latency at {top_level} concurrent requests",
                    "Front page (/) vs REST /wp/v2/posts (lower is better)")]
    body.append(rect(rx, 66, 9.5, 9.5, ACCENT, 2))
    body.append(text(rx + 15, 75, "Front page (/)", 11.5, MUTED))
    body.append(rect(rx + 122, 66, 9.5, 9.5, GRAY, 2))
    body.append(text(rx + 137, 75, "REST /wp/v2/posts", 11.5, MUTED))
    rows = []
    for k, lab in P99:
        hp = get(S, k, "scaling", "home", top_level, "p99")
        rp = get(S, k, "scaling", "rest-posts", top_level, "p99")
        if hp is not None or rp is not None:
            rows.append((lab, hp, rp))
    bl, bw, ry, rh = 652, 190, 104, 46
    vmax = max(max(v or 0 for v in r[1:]) for r in rows) or 1
    for i, (lab, hp, rp) in enumerate(rows):
        y = ry + i * rh
        body.append(text(bl - 12, y + 16, lab, 12.5, TEXT, "end"))
        for j, (v, c, tc, wgt) in enumerate(((hp, ACCENT, TEXT, 700), (rp, GRAY, MUTED, 400))):
            if v is None:
                continue
            w = max(bw * v / vmax, 3)
            body.append(rect(bl, y + j * 14, w, 10, c))
            body.append(text(bl + w + 7, y + 9 + j * 14, ms(v), 11, tc, weight=wgt, family=MONO))
    H2 = max(H, ry + len(rows) * rh + 10)
    return card(W, H2, body).replace(f'height="{H}" viewBox="0 0 {W} {H}"', f'height="{H2}" viewBox="0 0 {W} {H2}"').replace(
        f'<rect width="{W}" height="{H}"', f'<rect width="{W}" height="{H2}"'), W, H2


# ---------------------------------------------------------------- text bits

def php_label(S, setup):
    php = get(S, setup, "php") or {}
    ver = ".".join(str(php.get("php") or "").split(".")[:2]) or short_php(get(S, setup, "versions"))
    return f"{ver} + OPcache + JIT" if (php.get("jit") or {}).get("on") else f"{ver} + OPcache"


def short_php(v):
    php = (v or {}).get("php", "")
    return ".".join(php.split(".")[:2]) if php else "8"


def content_line(s):
    gen = os.path.join(BENCH, "content", "gen.py")
    posts, products = "1,000 posts", "200 products"
    try:
        src = open(gen).read()
        import re
        m = re.search(r"^POSTS, PAGES, PRODUCTS\s*=\s*(\d+),\s*(\d+),\s*(\d+)", src, re.M)
        if m:
            posts, products = f"{int(m.group(1)):,} posts", f"{int(m.group(3)):,} products"
    except OSError:
        pass
    return f"{posts} · {products}"


# ---------------------------------------------------------------- PNG

def chrome():
    for c in (os.environ.get("CHROME"), "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
              "/Applications/Chromium.app/Contents/MacOS/Chromium", shutil.which("google-chrome"),
              shutil.which("chromium"), shutil.which("chromium-browser"), shutil.which("chrome")):
        if c and os.path.exists(c):
            return c
    return None


def png(svg, w, h, path, browser):
    with tempfile.TemporaryDirectory(dir=os.path.dirname(os.path.abspath(path)), prefix=".chart-") as tmp:
        page = os.path.join(tmp, "chart.html")
        with open(page, "w") as f:
            f.write('<!doctype html><meta charset="utf-8"><style>html,body{margin:0;background:transparent}'
                    'svg{display:block}</style>' + svg)
        subprocess.run([browser, "--headless=new", "--disable-gpu", "--hide-scrollbars", "--no-first-run",
                        f"--user-data-dir={os.path.join(tmp, 'profile')}", "--force-device-scale-factor=2",
                        "--default-background-color=00000000", f"--window-size={w},{h}",
                        f"--screenshot={path}", "file://" + page],
                       check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=120)


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("summary")
    ap.add_argument("--out", default=os.path.join(ROOT, "docs", "readme", "bench"))
    a = ap.parse_args()
    s = json.load(open(a.summary))
    os.makedirs(a.out, exist_ok=True)
    browser = chrome()
    if not browser:
        print("charts: no Chrome found (set CHROME=…); writing SVG only", file=sys.stderr)
    for name, fn in (("throughput-dynamic", chart_dynamic), ("throughput-cache", chart_cache),
                     ("scaling-and-latency", chart_scaling)):
        r = fn(s)
        if not r:
            print(f"charts: {name}: no data, skipped")
            continue
        svg, w, h = r
        with open(os.path.join(a.out, name + ".svg"), "w") as f:
            f.write(svg)
        if browser:
            png(svg, w, h, os.path.join(a.out, name + ".png"), browser)
        print(f"charts: {os.path.join(a.out, name)}.{'png' if browser else 'svg'}")


if __name__ == "__main__":
    main()
