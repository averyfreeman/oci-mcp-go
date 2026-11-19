# OCI MCP Go plugin package

This directory is the portable plugin source. It contains no OCI credentials and intentionally does not include a compiled executable. Build a Linux or macOS package with `package.sh`; the resulting directory contains `plugin.json`, `mcp.json`, the workflow skills, license notices, and the matching native binary under `bin/`.

The MCP server starts as a local stdio process with no arguments. It reads OCI profile and policy settings from the local configuration file. Direct stdio hosts can provide profile overrides through the environment.

Build and validate instructions are in [the install guide](../../docs/oci-go-install.md).
