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
      if [[ $# -lt 2 || -z "${2:-}" ]]; then
        echo "Missing value for --version" >&2
        exit 2
      fi
      VERSION="$2"
      shift 2
      ;;
    --date)
      if [[ $# -lt 2 || -z "${2:-}" ]]; then
        echo "Missing value for --date" >&2
        exit 2
      fi
      DATE="$2"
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
import tempfile

version, release_date, apply_flag = sys.argv[1], sys.argv[2], sys.argv[3] == "true"

if version and not re.match(r"^\d+\.\d+\.\d+([-.][0-9A-Za-z.]+)?$", version):
    print(f"Invalid --version (expected semver like 0.1.15): {version}", file=sys.stderr)
    sys.exit(2)

canonical = [
    ("added", "Added"),
    ("changed", "Changed"),
    ("fixed", "Fixed"),
    ("removed", "Removed"),
]
cat_map = dict(canonical)
order = [title for _, title in canonical]

def parse_sections(body):
    sections = {}
    extra_order = []
    preamble = []
    current = None
    for raw_line in body.splitlines():
        line = raw_line.rstrip()
        if line.startswith("### "):
            current = line[4:].strip()
            if current not in sections:
                sections[current] = []
                if current not in order:
                    extra_order.append(current)
            continue
        if not line:
            continue
        if current is None:
            preamble.append(line)
        else:
            sections[current].append(line)
    return preamble, sections, extra_order

def render_sections(preamble, sections, extra_order):
    out = []
    if preamble:
        out.extend(preamble)
        out.append("")
    for title in order + extra_order:
        items = sections.get(title) or []
        if items:
            out.append(f"### {title}")
            out.append("")
            out.extend(items)
            out.append("")
    return "\n".join(out).rstrip()

frag_sections = {title: [] for title in order}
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
    consumed.append(path)
    if not text:
        continue
    for line in text.splitlines():
        line = line.rstrip()
        if not line:
            continue
        if not line.startswith("- ") and not line.startswith("  "):
            line = "- " + line
        frag_sections[section].append(line)

if not apply_flag:
    preview = render_sections([], frag_sections, [])
    if not preview:
        print("No changelog.d fragments found.")
    else:
        print(preview)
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

preamble, merged_sections, extra_order = parse_sections(existing_unreleased)
for title in order:
    if frag_sections[title]:
        merged_sections.setdefault(title, []).extend(frag_sections[title])

combined = render_sections(preamble, merged_sections, extra_order)

if version:
    if not combined:
        print("Nothing to release under [Unreleased] or changelog.d/.", file=sys.stderr)
        sys.exit(1)
    replacement = f"\n\n## [{version}] - {release_date}\n\n{combined}\n"
else:
    replacement = f"\n\n{combined}\n" if combined else "\n"

updated = changelog[:after_marker] + replacement + changelog[unreleased_end:]
fd, tmp_path = tempfile.mkstemp(prefix=".CHANGELOG.", dir=".")
try:
    with os.fdopen(fd, "w", encoding="utf-8") as f:
        f.write(updated)
    os.replace(tmp_path, "CHANGELOG.md")
except Exception:
    if os.path.exists(tmp_path):
        os.remove(tmp_path)
    raise

for path in consumed:
    os.remove(path)

print(f"Updated CHANGELOG.md from {len(consumed)} fragment(s).")
PY
