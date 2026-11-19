# OCI Go MCP operations

## Give the server a narrow OCI scope

Create separate OCI principals for reads and writes. Grant them only the operation permissions they need in the designated compartment. Use the service's OCI IAM permission reference for the enabled operations, including scope checks that require reads before a write. For compute launch, grant access to the approved image and subnet. For private buckets, the namespace and bucket metadata checks also need read access. The Go process matches the profile's tenancy and region to its policy, then enforces local compartment and operation allowlists alongside OCI IAM.

Run the server under an identity that can read its OCI profile and journal. Keep the policy and journal directory owner-writable only. If a client agent can run arbitrary local commands, run the server under a separate trusted identity with access to the OCI API signing keys. Protect the approval signing key in a separate trusted operator environment. Possession of the OCI write credentials can bypass the MCP approval interface.

Use `oci-mcp-go catalog` to see supported IDs before writing a policy. At runtime, `search` lists only operations the policy permits. Use `search` with `id` to get an exact argument schema.

## Inventory and investigate

Run `execute` with `mode: "run"` and one or more read steps. Each step has a unique `id`, an `operation`, and an `arguments` object. Use `fields` to choose top-level result fields. In a later read step, an argument such as `{"$ref":"list.items.0.id"}` resolves the first projected resource ID from the earlier `list` step. Pass `nextPage` as the next step's `page` when it appears. Bound Monitoring queries to one compartment and a time range of at most 24 hours.

For instance troubleshooting, list instances and VNIC attachments in the same compartment, inspect a selected VNIC, then look up or summarize an OCI Monitoring metric. Resource search is scoped to one compartment per call. Find and inspect resources before planning changes.

## Review and apply changes

1. Call `execute` with `mode: "prepare"` and concrete write steps. Supply `compartmentId` even when the target already has a resource OCID. Review the exact targets, inputs, and reported preconditions.
2. Save the returned structured JSON plan to an operator-accessible file. Use `oci-mcp-go sign PLAN_FILE PRIVATE_KEY_FILE` from a trusted operator terminal. It displays the preview and asks for the digest. Plans expire five minutes after preparation.
3. Call `execute` with `mode: "apply"`, `planId`, and the signature. The server claims approval once and checks current OCI state before each dispatch. Keep the resulting plan ID for follow-up.
4. Call `execute` with `mode: "status"` and the plan ID. Verify the resource state with the corresponding read operations. Re-prepare only after reconciling previous outcomes.

Examples of change workflows:

- **Private compute.** Find images, shapes, availability domains, and a private subnet. Launch with explicit image, shape, subnet and availability domain. An optional OpenSSH public key and scoped NSGs can be included. Check instance and work-request status. Start, stop, soft-reset, tag, or terminate a specific instance under separate approval. Termination preserves boot and launch-created data volumes. A test operator must track and clean up retained volumes separately.
- **Private networking.** Create a VCN, verify its returned ID, and prepare a new plan for its private subnet and optional NSG. Add or remove a specific NSG rule. The v1 route operation replaces one specific destination through a verified NAT gateway and preserves other routes. Delete only identified resources after checking dependencies. OCI may refuse deletion of attached resources.
- **Private Object Storage.** Use the profile's Object Storage namespace. Create a private bucket, merge free-form tags, and verify object metadata. Delete only an explicitly targeted private bucket after checks for objects, object versions, and multipart uploads.

Use tags for labels only. Plans, journals, and selected results are available to the operator and may include infrastructure identifiers, tag inputs, and prior values needed for review. Use synthetic tags and names in tests.

## Resolve interrupted changes

- **Prepared.** No OCI mutation has been dispatched. Check expiry and prepare a fresh plan if needed.
- **Submitted.** OCI returned a work-request ID. Poll status until it reaches a terminal state. Later steps that depend on a submitted operation require a fresh plan after verification.
- **Dispatching or uncertain.** Inspect the recorded request IDs and target state. If OCI reports the write landed, use the existing resource. If there is insufficient evidence, investigate through OCI service activity and Audit before creating another plan. Each approval can be claimed once.
- **Partial or failed.** Check the exact outcomes of every step and the remaining step IDs. Plan the correction or cleanup separately. Successfully applied steps stay in effect until an operator changes them.

## Canary, upgrade, and rollback

Use a dedicated OCI compartment for live acceptance and a small scope for the first production canary. Verify read-only startup, one approved create → inspect → cleanup workflow per write domain, no unauthorized dispatch, and journal outcomes that match OCI state. Record denied changes, throttles, timeouts and unresolved journal entries. Keep a baseline for requests, token usage, and latency.

Treat the journal as durable operator state. Back it up with SQLite's backup command or with the server stopped. During rollback, set `disableWrites` first, retain the approval configuration and journal, and reconcile pending work requests. Use the last verified release and schema combination. Preserve the current journal backup before starting the older binary. Invalidate expired or incompatible approvals by preparing new plans against the deployed version.

For an SDK update, change the pin, regenerate coverage, classify any newly discovered service packages, review adapter or endpoint changes, and run CI plus the canary before publishing separate checksummed build artifacts.

## Run dedicated compartment acceptance

Set `OCI_MCP_TEST_TENANCY`, `OCI_MCP_TEST_REGION`, `OCI_MCP_TEST_COMPARTMENT`, and `OCI_MCP_TEST_READ_PROFILE` to the dedicated compartment scope. Optionally set `OCI_CONFIG_FILE` for a non-default OCI profile file. Start with authenticated inventory checks.

```sh
cd go
OCI_MCP_LIVE_TEST=1 go test ./internal/server -run '^TestLiveDedicatedCompartment$' -count=1 -v
```

For create-and-cleanup checks, also set `OCI_MCP_TEST_WRITE_PROFILE` to the separate test principal and run with `OCI_MCP_LIVE_TEST_WRITES=1`. This uses an ephemeral test approval key and attempts to remove only acknowledged test resources. This suite signs and applies private bucket and VCN/subnet changes. Live compute acceptance requires an approved test image, subnet, and shape and a cleanup plan for preserved volumes. It is a separate canary step.
