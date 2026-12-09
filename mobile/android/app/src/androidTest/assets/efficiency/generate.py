#!/usr/bin/env python3
"""Generate the synthetic efficiency reports the Android screenshot test renders.

Every value is invented by a seeded random walk: no real account data. The
reports have the shape of GET /v1/metrics/efficiency (see
docs/design/allowance-efficiency.md). Run from this directory:

    python3 generate.py
"""
import json
import random
from datetime import datetime, timedelta, timezone

NOW = datetime(2026, 7, 20, 19, 0, tzinfo=timezone.utc)
WEEK = timedelta(days=7)
MONTH = timedelta(days=30)

# id, label, provider, windows, mean used, monthly, measured Redline, early every n windows
ACCOUNTS = [
    ("claude-main", "Main", "claude", 20, 0.70, False, True, 0),
    ("codex-main", "Codex", "codex", 40, 0.74, False, True, 3),
    ("claude-alex", "Alex", "claude", 6, 0.72, False, False, 0),
    ("claude-blair", "Blair", "claude", 5, 0.60, False, False, 0),
    ("claude-casey", "Casey", "claude", 5, 0.42, False, False, 0),
    ("claude-drew", "Drew", "claude", 5, 0.50, False, False, 0),
    ("claude-emery", "Emery", "claude", 5, 0.62, False, False, 0),
    ("cursor-main", "Cursor", "cursor", 2, 0.15, True, False, 0),
]
# The last window of a few accounts is fixed so each layout shows its cases:
# a nearly full early window with Redline, a half-used one, an untouched one.
LAST = {
    "codex-main": (0.98, 0.20, True),
    "claude-main": (0.51, 0.06, False),
    "claude-emery": (1.0, None, False),
    "claude-drew": (0.35, None, False),
    "cursor-main": (0.18, None, False),
}


def iso(at):
    return at.astimezone(timezone.utc).isoformat().replace("+00:00", "Z")


def account_windows(spec, rng):
    ident, _, _, count, mean, monthly, measured, early_every = spec
    end = NOW - timedelta(hours=rng.randint(6, 60))
    windows = []
    for index in range(count):
        newest = index == 0
        used, redline, early = LAST.get(ident, (None, None, False)) if newest else (None, None, False)
        if not newest:
            early = bool(early_every) and index % early_every == 1
        if used is None:
            used = round(min(1, max(0.05, mean + rng.uniform(-0.3, 0.3))), 2)
        if measured and redline is None:
            redline = round(min(used, rng.uniform(0, 0.15)), 3)
        length = MONTH if monthly else (timedelta(days=rng.randint(1, 4)) if early else WEEK)
        windows.insert(0, {
            "started_at": iso(end - length), "ended_at": iso(end), "kind": "early" if early else "scheduled",
            "used": used, "lost": round(1 - used, 3), "redline": redline if measured else None,
            "redline_runs": int((redline or 0) * 200),
        })
        end -= length + (timedelta(0) if early else timedelta(minutes=rng.randint(1, 30)))
    return windows


def curve(window, rng):
    start = datetime.fromisoformat(window["started_at"].replace("Z", "+00:00"))
    stop = datetime.fromisoformat(window["ended_at"].replace("Z", "+00:00"))
    points, used = [], 0.0
    for index in range(96):
        t = index / 95
        used = window["used"] if index == 95 else min(window["used"], max(used, window["used"] * t ** 1.5 + rng.uniform(-0.02, 0.02)))
        redline = (window["redline"] or 0) * max(0.0, (t - 0.55) / 0.45)
        points.append({"at": iso(start + (stop - start) * t), "used": round(used, 3), "redline": round(min(used, redline), 3)})
    return points


def report(range_name, count):
    rng = random.Random(20260720)
    chosen = ACCOUNTS[:1] if count == 1 else ACCOUNTS[:2] if count == 2 else ACCOUNTS
    groups = {"weekly": [], "monthly": []}
    for spec in chosen:
        windows = account_windows(spec, rng)
        kept = windows[-1:] if range_name == "last" else windows
        last = dict(kept[-1], curve=curve(kept[-1], rng))
        lost = round(sum(window["lost"] for window in kept), 3)
        known = [window["redline"] for window in kept if window["redline"] is not None]
        groups["monthly" if spec[5] else "weekly"].append({
            "provider_account_id": spec[0], "label": spec[1], "provider": spec[2],
            "windows": len(kept), "early_windows": sum(window["kind"] == "early" for window in kept),
            "used": round(1 - lost / len(kept), 3), "lost": lost,
            "redline": round(sum(known), 3) if spec[6] else None, "history": kept, "last_window": last,
        })
    out = {"range": range_name, "exclude_early": False, "groups": []}
    for period, accounts in groups.items():
        if not accounts:
            continue
        accounts.sort(key=lambda account: (-round(account["used"] * 100), account["lost"]))
        windows = sum(account["windows"] for account in accounts)
        lost = round(sum(account["lost"] for account in accounts), 3)
        measured = [account["redline"] for account in accounts if account["redline"] is not None]
        out["groups"].append({"period": period, "unit": "wk" if period == "weekly" else "mo", "totals": {
            "windows": windows, "early_windows": sum(account["early_windows"] for account in accounts),
            "used": round(1 - lost / windows, 3), "lost": lost, "redline": round(sum(measured), 3) if measured else None,
        }, "accounts": accounts})
    return out


if __name__ == "__main__":
    for range_name in ("last", "all"):
        for count in (1, 2, 8):
            with open(f"{range_name}-{count}.json", "w") as handle:
                json.dump(report(range_name, count), handle, indent=1)
                handle.write("\n")
