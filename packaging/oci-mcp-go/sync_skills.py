#!/usr/bin/env python3
"""Copy repository OCI operator skills into the portable plugin package."""

from __future__ import annotations

import argparse
import filecmp
import shutil
from pathlib import Path

PACKAGE_ROOT = Path(__file__).resolve().parent
REPO_ROOT = PACKAGE_ROOT.parents[1]
SOURCE_ROOT = REPO_ROOT / ".agents" / "skills"
DEST_ROOT = PACKAGE_ROOT / "skills"


def skill_names() -> list[str]:
    return sorted(path.name for path in SOURCE_ROOT.glob("oci-*") if path.is_dir() and (path / "SKILL.md").is_file())


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--check", action="store_true", help="fail if the package copy is out of date")
    args = parser.parse_args()

    names = skill_names()
    if not names:
        parser.error(f"no oci-* skill directories found under {SOURCE_ROOT}")

    stale = []
    packaged_names = sorted(path.name for path in DEST_ROOT.glob("oci-*") if path.is_dir())
    for name in names:
        source = SOURCE_ROOT / name / "SKILL.md"
        target_dir = DEST_ROOT / name
        target = target_dir / "SKILL.md"
        if not source.is_file():
            parser.error(f"missing skill file: {source}")
        if args.check:
            if not target.is_file() or not filecmp.cmp(source, target, shallow=False):
                stale.append(name)
        else:
            target_dir.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(source, target)

    if args.check:
        if stale or packaged_names != names:
            details = []
            if stale:
                details.append("out of date: " + ", ".join(stale))
            if packaged_names != names:
                details.append("source/package skill sets differ")
            print("; ".join(details))
            return 1
        print(f"validated {len(names)} synchronized OCI skills")
        return 0

    for old_name in sorted(set(packaged_names) - set(names)):
        shutil.rmtree(DEST_ROOT / old_name)

    print(f"copied {len(names)} OCI skills into {DEST_ROOT}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
