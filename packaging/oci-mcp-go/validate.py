#!/usr/bin/env python3
"""Validate portable plugin files and synchronized OCI skills without a running server."""

from __future__ import annotations

import argparse
import json
import re
import sys
from pathlib import Path

PACKAGE_SOURCE = Path(__file__).resolve().parent
REPO_ROOT = PACKAGE_SOURCE.parents[1]
PLUGIN_SCHEMA = "https://agent-plugins.org/schemas/1.0.0/plugin.schema.json"
MCP_SCHEMA = "https://agent-plugins.org/schemas/1.0.0/mcp.schema.json"


def fail(message: str) -> None:
    raise ValueError(message)


def read_json(path: Path) -> dict:
    try:
        value = json.loads(path.read_text(encoding="utf-8"))
    except (OSError, json.JSONDecodeError) as exc:
        fail(f"cannot read valid JSON from {path}: {exc}")
    if not isinstance(value, dict):
        fail(f"expected a JSON object in {path}")
    return value


def skill_frontmatter(path: Path, expected_name: str) -> None:
    content = path.read_text(encoding="utf-8")
    if not content.startswith("---\n"):
        fail(f"{path} must start with YAML frontmatter")
    closing = content.find("\n---\n", 4)
    if closing < 0:
        fail(f"{path} is missing closing YAML frontmatter")
    frontmatter = content[4:closing]
    name_match = re.search(r"^name:\s*(.+?)\s*$", frontmatter, re.MULTILINE)
    description_match = re.search(r"^description:\s*(.+?)\s*$", frontmatter, re.MULTILINE)
    if not name_match or name_match.group(1).strip("\"'") != expected_name:
        fail(f"{path} must declare name: {expected_name}")
    if not description_match or not description_match.group(1).strip("\"'"):
        fail(f"{path} must declare a non-empty description")


def validate(package: Path, require_binary: bool) -> None:
    package = package.resolve()
    manifest = read_json(package / "plugin.json")
    if manifest.get("$schema") != PLUGIN_SCHEMA:
        fail("plugin.json must target the portable Agent Plugins 1.0.0 schema")
    if manifest.get("name") != "oci-mcp-go" or not manifest.get("version"):
        fail("plugin.json must identify the oci-mcp-go plugin and its version")
    if not manifest.get("description"):
        fail("plugin.json must include a description")

    mcp = read_json(package / "mcp.json")
    if set(mcp) != {"$schema", "mcpServers"} or mcp.get("$schema") != MCP_SCHEMA:
        fail("mcp.json must contain only the portable schema and mcpServers")
    servers = mcp.get("mcpServers")
    if not isinstance(servers, dict) or set(servers) != {"oci"}:
        fail("mcp.json must define exactly one server named oci")
    server = servers["oci"]
    if not isinstance(server, dict) or set(server) != {"type", "command", "args", "cwd"}:
        fail("the oci server entry must contain only type, command, args, and cwd")
    if server.get("type") != "stdio":
        fail("the oci MCP server must use stdio")
    command = server.get("command")
    if command != "./bin/oci-mcp-go":
        fail("the oci MCP server must launch its bundled oci-mcp-go binary")
    if server.get("args", []) != []:
        fail("the plugin must launch oci-mcp-go with no arguments")
    if server.get("cwd") != "${PLUGIN_ROOT}":
        fail("the plugin must run with its root as the working directory")
    packaged_skills = sorted(path.name for path in (package / "skills").glob("oci-*") if path.is_dir())
    if not packaged_skills:
        fail("the plugin package has no OCI operator skills")
    for name in packaged_skills:
        skill_frontmatter(package / "skills" / name / "SKILL.md", name)

    if package == PACKAGE_SOURCE.resolve():
        source_root = REPO_ROOT / ".agents" / "skills"
        source_skills = sorted(path.name for path in source_root.glob("oci-*") if path.is_dir() and (path / "SKILL.md").is_file())
        if source_skills != packaged_skills:
            fail("repository and packaged OCI skill sets differ; run sync_skills.py")
        for name in source_skills:
            source = source_root / name / "SKILL.md"
            bundled = package / "skills" / name / "SKILL.md"
            if not source.is_file() or source.read_bytes() != bundled.read_bytes():
                fail(f"packaged skill {name} is stale; run sync_skills.py")

    if require_binary:
        binary = package / command.removeprefix("./")
        if not binary.is_file():
            fail(f"bundled binary is missing: {binary}")
        if not binary.stat().st_size:
            fail(f"bundled binary is empty: {binary}")
        if not binary.stat().st_mode & 0o111:
            fail(f"bundled binary is not executable: {binary}")
        for legal_notice in ("LICENSE", "NOTICE"):
            if not (package / legal_notice).is_file():
                fail(f"plugin package is missing {legal_notice}")


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--package", type=Path, default=PACKAGE_SOURCE, help="portable plugin root to validate")
    parser.add_argument("--require-binary", action="store_true", help="require an executable in bin/")
    args = parser.parse_args()
    try:
        validate(args.package, args.require_binary)
    except (ValueError, OSError) as exc:
        print(f"plugin validation failed: {exc}", file=sys.stderr)
        return 1
    print(f"validated portable OCI plugin at {args.package}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
