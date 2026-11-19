# OCI Go MCP architecture

## Decision

Build an independent Go module alongside the Python package. Oracle OCI Go SDK v65 provides typed requests, signing, endpoints and response types. The official MCP Go SDK serves stdio. A generated inventory tracks SDK coverage. A reviewed adapter registry defines executable coverage.

Expose progressive discovery and bounded typed plans as two MCP tools. Use read and write profiles scoped by local policy. The operator reviews a concrete plan from a trusted environment and signs its digest. A local journal tracks dispatch, OCI request IDs, and reconciliation.

Keep workflow skills in the repository and copy them into a local Codex plugin. The plugin launches the Go binary directly.

## Consequences

The first release can ship useful writes without porting all Python tool contracts. Cloudflare's approach informs discovery and execution, while OCI-specific comparisons determine actual token savings. Existing Python tools furnish migration examples and evaluation baselines. Hosted transport and public marketplace review are independent release decisions.
