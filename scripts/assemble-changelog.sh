#!/usr/bin/env bash
set -euo pipefail

# Assemble changelog.d/<slug>.<added|changed|fixed|removed>.md fragments into CHANGELOG.md.
# Usage:
#   scripts/assemble-changelog.sh                        # preview grouped fragments
#   scripts/assemble-changelog.sh --version 0.1.15 --apply

VERSION=""
APPLY="false"
DATE="$(date +%Y-%m-%d)"

while [[ $# -gt 0 ]]; do
  case "$1" in
    --version)
      VERSION="${2:-}"
      shift 2
      ;;
    --date)
      DATE="${2:-}"
      shift 2
      ;;
    --apply)
      APPLY="true"
      shift
      ;;
    -h|--help)
      sed -n '3,8p' "$0"
      exit 0
      ;;
    *)
      echo "Unknown argument: $1" >&2
      exit 2
      ;;
  esac
done

python3 - "$VERSION" "$DATE" "$APPLY" <<'PY'
import glob
import os
import re
import sys

version, release_date, apply_flag = sys.argv[1], sys.argv[2], sys.argv[3] == "true"
categories = [
    ("added", "Added"),
    ("changed", "Changed"),
    ("fixed", "Fixed"),
    ("removed", "Removed"),
]
cat_map = dict(categories)
grouped = {name: [] for _, name in categories}
consumed = []

for path in sorted(glob.glob("changelog.d/*.md")):
    base = os.path.basename(path)
    if base.lower() == "readme.md":
        continue
    m = re.match(r"^.+\.(added|changed|fixed|removed)\.md$", base)
    if not m:
        print(f"Invalid changelog fragment filename (expected <slug>.<added|changed|fixed|removed>.md): {path}", file=sys.stderr)
        sys.exit(1)
    section = cat_map[m.group(1)]
    text = open(path, encoding="utf-8").read().strip()
    if not text:
        continue
    for line in text.splitlines():
        line = line.rstrip()
        if not line:
            continue
        if not line.startswith("- ") and not line.startswith("  "):
            line = "- " + line
        grouped[section].append(line)
    consumed.append(path)

lines = []
for _, title in categories:
    if grouped[title]:
        lines.append(f"### {title}")
        lines.append("")
        lines.extend(grouped[title])
        lines.append("")

rendered = "\n".join(lines).rstrip()

if not apply_flag:
    if not rendered:
        print("No changelog.d fragments found.")
    else:
        print(rendered)
    sys.exit(0)

if not os.path.exists("CHANGELOG.md"):
    print("CHANGELOG.md not found", file=sys.stderr)
    sys.exit(1)

changelog = open("CHANGELOG.md", encoding="utf-8").read()
marker = "## [Unreleased]"
idx = changelog.find(marker)
if idx == -1:
    print("CHANGELOG.md is missing '## [Unreleased]' heading", file=sys.stderr)
    sys.exit(1)

after_marker = idx + len(marker)
next_heading = re.search(r"\n## \[", changelog[after_marker:])
unreleased_end = after_marker + next_heading.start() if next_heading else len(changelog)
existing_unreleased = changelog[after_marker:unreleased_end].strip()

combined_parts = [p for p in (existing_unreleased, rendered) if p]
combined = "\n\n".join(combined_parts)

if version:
    if not combined:
        print("Nothing to release under [Unreleased] or changelog.d/.", file=sys.stderr)
        sys.exit(1)
    replacement = f"\n\n## [{version}] - {release_date}\n\n{combined}\n"
else:
    replacement = f"\n\n{combined}\n" if combined else "\n"

updated = changelog[:after_marker] + replacement + changelog[unreleased_end:]
open("CHANGELOG.md", "w", encoding="utf-8").write(updated)

for path in consumed:
    os.remove(path)

print(f"Updated CHANGELOG.md from {len(consumed)} fragment(s).")
PY
