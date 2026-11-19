# OCI Go MCP delivery

The approved architecture and scope are recorded in [the ADR](docs/adr/0001-oci-go-mcp.md). Start with fake OCI services. Live changes require a dedicated test compartment and documented cleanup.

### Task 1: Adopt the development skill and record decisions

Validate the skill, glossary and architecture.

### Task 2: Ship the read-only tracer

Depends on 1. Use stdio and the official SDKs. Verify catalog lookup, scoped instance listing, pagination and limits.

### Task 3: Generate and classify the SDK inventory

Depends on 2. Generate deterministic coverage metadata and review SDK changes in CI.

### Task 4: Authorize the first write

Depends on 2. Preview, sign, apply and journal a conditional instance tag update. Verify stale state, replay and uncertain outcomes.

### Task 5: Complete launch reads

Depends on 3. Add identity, search, compute, networking, storage, OKE, Functions, database, Vault and monitoring. Verify compact fields and work request routing.

### Task 6: Complete launch writes

Depends on 4 and 5. Add private compute, networking and bucket workflows with explicit targets and test compartment cleanup.

### Task 7: Package operator skills and native binaries

Depends on 5 and 6. Verify the local Codex marketplace install and document manual stdio configuration.

### Task 8: Measure and release

Depends on 7. Compare completed-task token usage, latency and success against the full and filtered Python baseline and a scope-matched flat Go baseline.

### Task 9: Operate and expand

Depends on 8. Canary, publish checksums and document rollback, journal recovery, and SDK upgrades.
