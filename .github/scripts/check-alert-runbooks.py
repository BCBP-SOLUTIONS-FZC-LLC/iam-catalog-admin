#!/usr/bin/env python3
"""Check that every alert links to its runbook entry, and add missing links.

Every `- alert: <Name>` rule in the alerting-rule files below must carry
`runbook: "docs/observability/runbooks.md#<anchor>"`, where <anchor> is the
GitHub slug of the runbooks.md heading that names the alert (a heading may
name several alerts, separated by " / "). Fails when an alert has no heading,
no annotation, or an annotation pointing at the wrong heading.

Usage:
  check-alert-runbooks.py          # check (CI)
  check-alert-runbooks.py --write  # insert/repair the annotations in place
"""
import re
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
RUNBOOKS = ROOT / "docs/observability/runbooks.md"
RULE_FILES = [
    "deploy/monitoring/app-alerts.yml",
    "deploy/monitoring/slo-rules.yml",
    "deploy/monitoring/schema-registry-alerts.yml",
    "deploy/helm/templates/prometheusrule.yaml",
]
RUNBOOK_PREFIX = "docs/observability/runbooks.md#"


def github_slug(heading):
    slug = heading.strip().lower()
    slug = re.sub(r"[^\w\- ]", "", slug)
    return slug.replace(" ", "-")


def heading_anchors():
    """Map alert name -> anchor of the heading naming it."""
    anchors = {}
    for line in RUNBOOKS.read_text(encoding="utf-8").splitlines():
        m = re.match(r"^#{2,4} (.+)$", line)
        if not m:
            continue
        heading = m.group(1)
        for name in (part.strip() for part in heading.split(" / ")):
            if re.fullmatch(r"[A-Za-z0-9]+", name):
                anchors[name] = github_slug(heading)
    return anchors


def process(path, anchors, write):
    lines = path.read_text(encoding="utf-8").splitlines(keepends=True)
    problems = []
    out = []
    i = 0
    while i < len(lines):
        line = lines[i]
        m = re.match(r"^(\s*)- alert:\s*(\S+)", line)
        if not m:
            out.append(line)
            i += 1
            continue
        rule_indent = len(m.group(1))
        name = m.group(2)
        # The rule's block: until the next line at or above the rule's "- " indent.
        j = i + 1
        while j < len(lines):
            stripped = lines[j].lstrip()
            indent = len(lines[j]) - len(stripped)
            if stripped and not stripped.startswith("#") and indent <= rule_indent:
                break
            j += 1
        block = lines[i:j]
        anchor = anchors.get(name)
        if anchor is None:
            problems.append(f"{path.relative_to(ROOT)}: alert {name} has no heading in {RUNBOOKS.relative_to(ROOT)}")
            out.extend(block)
            i = j
            continue
        want = f'runbook: "{RUNBOOK_PREFIX}{anchor}"'
        existing = [k for k, l in enumerate(block) if re.match(r"^\s*runbook:", l)]
        if existing:
            k = existing[0]
            if block[k].strip() != want:
                problems.append(f"{path.relative_to(ROOT)}: alert {name} runbook is {block[k].strip()!r}, want {want!r}")
                block[k] = block[k][: len(block[k]) - len(block[k].lstrip())] + want + "\n"
        else:
            ann = [k for k, l in enumerate(block) if re.match(r"^\s*annotations:\s*$", l)]
            if not ann:
                problems.append(f"{path.relative_to(ROOT)}: alert {name} has no annotations block")
            else:
                k = ann[0]
                indent = len(block[k]) - len(block[k].lstrip()) + 2
                problems.append(f"{path.relative_to(ROOT)}: alert {name} has no runbook annotation")
                block.insert(k + 1, " " * indent + want + "\n")
        out.extend(block)
        i = j
    if write:
        path.write_text("".join(out), encoding="utf-8")
    return problems


def main():
    write = "--write" in sys.argv[1:]
    anchors = heading_anchors()
    problems = []
    for rel in RULE_FILES:
        problems += process(ROOT / rel, anchors, write)
    if write:
        print(f"updated runbook annotations ({len(problems)} change(s) or problem(s))")
        for p in problems:
            if "no heading" in p or "no annotations block" in p:
                print(f"::error::{p}")
                return 1
        return 0
    for p in problems:
        print(f"::error::{p}")
    if problems:
        print("run: python3 .github/scripts/check-alert-runbooks.py --write")
        return 1
    print("every alert links to its runbook entry.")
    return 0


if __name__ == "__main__":
    sys.exit(main())
