---
name: cloudflare-code-mode-mcp-server
description: Design or modify the OCI MCP server's progressive discovery, typed execution plans, operation registry, and context-use benchmarks.
---

Use the [Cloudflare Code Mode article](https://blog.cloudflare.com/code-mode-mcp/) as the design reference for progressive discovery and bounded execution. The OCI server uses typed plans as its execution language.

- Keep search summaries compact. Return an exact input schema on operation lookup.
- Drive available operations from the reviewed adapter registry. Record the full pinned OCI SDK inventory in generated documentation.
- Bind every request to the configured tenancy, region, compartment, and operation policy. Let the OCI SDK sign requests and resolve endpoints.
- Use compact projections, bounded pagination, and explicit continuation. Measure completed-task tokens and success alongside tool schema size.
- Prepare concrete changes for operator review. Apply only the approved plan, then record and reconcile the result.
