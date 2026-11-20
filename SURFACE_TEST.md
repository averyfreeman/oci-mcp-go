# OCI MCP Surface Test Checklist

Use this checklist to validate `oci-mcp-go` from lowest expected cost to highest. Record date, commit, region, compartment, profile names (never credentials), outcome, and evidence for each run. Stop on unexpected resource ownership, scope, or billing behavior.

## Cost and safety rules

- [x] **$0 / local:** formatting, `go test ./...`, `go vet ./...`, OCI inventory check, and plugin packaging validation passed.
- [ ] **$0 / mocked:** MCP contracts, input validation, allowlist, and representative read handlers are covered by local tests. An exploratory all-read mock transport passed 27 adapters but failed 14 due to service-specific response fixtures; the temporary harness was removed rather than leaving a failing test. Full per-operation success/error/output-normalization coverage remains open.
- [ ] **No intentional resource charge / live reads:** use the dedicated test compartment and read-only profile. API request charges, if any, depend on OCI terms; no resources should be created.
- [ ] **Low and variable cost / live writes:** use only the dedicated test compartment and separate write profile; use unique `oci-mcp-acceptance-*` names; clean up in `defer`/finally and verify deletion. Object storage and VCN resources may incur usage charges or remain billable until deletion.
- [ ] **Potential ongoing hourly cost / compute:** use the existing dedicated test instance only for read/describe tests. Any launch, update, action, or termination is separately approved, time-bounded, and followed by cost/cleanup verification. Shape eligibility does not guarantee zero cost.
- [ ] **Potentially material or long-lived cost / managed services:** run last, only with an explicit per-service budget, lifecycle/cleanup plan, and approval. Skip if a safe disposable resource cannot be guaranteed.
- [ ] Confirm every live test targets the configured test tenancy, region, and compartment (never tenancy root or production); protect keys and config files from logs/artifacts.

## 1. Local build, inventory, and policy surfaces — expected cost: $0

- [x] Run Go formatting check and `go test ./...` from `go/`.
- [x] Validate `go/internal/server/supported.txt` against registry/catalog and ensure every enabled operation is classified and documented. `go run ./cmd/oci-inventory -check` checked 8,383 OCI SDK operations against generated coverage artifacts.
- [x] Validate generated coverage artifacts and classifications with the inventory check; it passed.
- [x] Validate plugin/package manifests and synchronized skills with `python3 packaging/oci-mcp-go/validate.py`; passed. Built and validated Linux/amd64, Linux/arm64, macOS/amd64, and macOS/arm64 packages in `/tmp`; all contain executable bundled binaries. Ran the Linux/amd64 catalog and confirmed all 57 supported operation IDs plus `oci.Scope.Current`. Host installation and execution of cross-compiled binaries remain untested.
- [x] Test policy JSON parsing for required tenancy/region/compartments/operations, unknown fields, trailing JSON, oversized files, write-profile prerequisites, absolute journal path, and invalid/missing values; synthetic OCI profile tests verify tenancy and region matching and reject missing/mismatched profile overrides (`runtime_test.go`). Credentials and signing are not exercised by these local tests.
- [x] Verify redacted OCI service failures omit raw service messages and retain only status/code/request ID (`TestOCIErrorRedactionAndWriteCertainty`); packaged files contain only manifests, bundled skills, notices, README, and binary. Approval journal private permissions are covered by its test.
- [x] OCI config and referenced `DEFAULT`/`TEST` signing-key file modes are `0600`; packaged artifact contains no config or key files. Key generation is tested for owner-only `0600` mode, matching public/private keys, and no overwrite; `sign` fails closed without a trusted terminal and rejects a synthetic group/world-readable dummy key in a PTY test.
- [ ] Process-log secret scanning remains unverified; no test output or package artifacts were found to contain credentials, but a dedicated redaction/log scan was not run.

## 2. MCP protocol and tool contract — expected cost: $0

- [x] Initialize an in-memory MCP client session; `TestInstanceInventoryOverMCP` establishes the session and confirms both tools are listed.
- [x] Runtime startup path `Open` accepts a synthetic read-only policy/profile; MCP session lists tools and discovers the scoped read schema without calling OCI (`TestOpenReadOnlyRuntimeServesMCPWithoutOCIRequests`).
- [x] Confirm `search` and `execute` are discoverable; test validates a keyword search, exact operation lookup/schema, structured execute result, and scope denial without dispatching an OCI request.
- [x] Search by functional area/class; test unsupported availability and unknown operation lookup. Exact operation lookup/schema and keyword search are covered by `TestInstanceInventoryOverMCP`.
- [x] Exercise a single `execute` read; nested multi-step references are exercised by `TestReadReferencesResolveNestedFieldsAndOnlyPastSteps`.
- [x] Verify representative pagination forwarding, result projection/redaction, invalid scope blocking, OCI write failures, and 64 KiB bounding through package tests.
- [x] Exercise malformed arguments, unknown IDs, empty list output, read errors, and oversized results end to end in `TestMCPContractSearchAndExecuteFailures`.
- [ ] Extended protocol negotiation and exhaustive schema description assertions remain untested end to end.
- [x] MCP caller cancellation returns without success in the two-second bound in `TestMCPContractSearchAndExecuteFailures`.

## 3. Scope, authorization, and approval lifecycle — expected cost: $0

- [x] Confirm compartment and operation allowlist rejection before OCI calls (`TestInstanceInventoryOverMCP`, approval/write tests).
- [x] Confirm read/write class separation and that writes flow through prepare/apply (change engine and approval package tests).
- [x] Prepare plans and validate canonical payload binding, scope, expiry, signatures, replay prevention, persistence, concurrent claims, and uncertain dispatch via `go/internal/approval` and server tests.
- [x] Reject altered, wrong-key, and malformed signatures; server tests also reject changed signed fields, expiry, replay, and scope mismatch.
- [x] `TestOpenRejectsSameReadAndWritePrincipal` verifies server startup rejects identical configured read/write OCI principals using synthetic profiles. Cross-profile live write success remains unverified because TEST lacks OCI permissions.

## 4. Mocked operation coverage — expected cost: $0

For every operation listed in `go/internal/server/supported.txt`, check success, required/optional arguments, OCI failure mapping, and output normalization with mocked OCI responses. Wiring/schema/handler presence and schema-generated argument validation are checked for all 57 enabled operations by `TestEverySupportedAdapterIsDiscoverableAndRunnable` and `TestEverySupportedOperationAcceptsSchemaGeneratedArguments`; neither executes every adapter. Group coverage by functional area:

- [ ] Identity: availability domains, compartments, region subscriptions.
- [ ] Compute: instance get/list, images, shapes, VNIC attachments; launch, update, action, terminate.
- [ ] Networking: VCNs, subnets, gateways, route tables, VNICs, NSGs and rules; create/update/delete and rule add/remove.
- [ ] Object storage: namespace, buckets, objects, work requests; create/update/delete bucket.
- [ ] Block storage: volumes.
- [ ] Container engine: clusters, node pools, work requests.
- [ ] Database: autonomous databases, DB systems.
- [ ] Functions: applications, functions.
- [ ] KMS: vaults and keys.
- [ ] Monitoring: alarms, metrics, metric summaries.
- [ ] Load balancing: load balancers and network load balancers.
- [ ] Resource search: resource types and searches.
- [ ] Work requests: work request status/details.
- [ ] Verify destructive and long-running operations require approval and report asynchronous work request IDs/states where applicable.

## 5. Live read-only acceptance — expected cost: no resource usage charge intended

Enable only `OCI_MCP_LIVE_TEST=1`; configure test tenancy, region, dedicated compartment, and read profile. Keep `OCI_MCP_LIVE_TEST_WRITES` unset/`0`.

- [x] Validate current scope and list instances, VCNs, subnets, and buckets through MCP `execute` (not direct SDK-only calls); the live suite passed against the configured dedicated compartment.
- [x] Read the known dedicated instance and its attached VNIC/subnet; verify it is private and belongs to the test compartment. No public IP was present and the subnet prohibits public IP assignment.
- [x] Exercise representative reads through MCP from each service family with `DEFAULT`: identity, compute, networking, block storage, OKE, database, Functions, KMS, monitoring alarms/metrics/data summaries, load balancer, network load balancer, Object Storage, and Resource Search all passed in the dedicated compartment. Instance → VNIC → subnet detail reads passed; the test also confirmed no public IP and a subnet that prohibits public IP assignment.
- [ ] Child reads for Objects, OKE node pools, Functions, and KMS keys were conditionally skipped because the test compartment had no accessible bucket, cluster, Functions application, or vault. Work request details need a known work request ID and remain untested.
- [x] Read-only server configuration (no write handler) rejects MCP `prepare` before dispatch; out-of-scope compartments are blocked before OCI calls. A dedicated read-only IAM principal and explicit production/root identifier rejection were not verified.

## 6. Live low-cost reversible writes — expected cost: low/usage-dependent

Enable `OCI_MCP_LIVE_TEST_WRITES=1` only after read acceptance; use the dedicated write profile, unique names, and an operator-visible cleanup record.

- [ ] Create a private bucket; list/get it, update metadata/tags, then delete it and verify it is gone. Retried 2026-11-19 with TEST: create failed with `409 BucketAlreadyExists` for the unique generated name; no bucket was created, so cleanup was not needed.
- [ ] Create a private VCN and subnet; verify lifecycle state and `prohibitPublicIpOnVnic`; delete subnet then VCN and verify cleanup. Retried 2026-11-19 with TEST: VCN create failed with `404 NotAuthorizedOrNotFound`; no VCN/subnet was created, so cleanup was not needed.
- [ ] Exercise approval denial and malformed-approval cases before approving any live write; confirm no OCI resource was created in rejected cases.
- [ ] Re-run list operations after cleanup; inspect the compartment for orphaned resources and record any cleanup failure immediately.

## 7. Compute write acceptance — potential hourly compute and boot-volume cost

- [ ] Only after explicit live-write approval, select a permitted shape/image in the test region and use the test subnet with no public IP; do not alter or terminate the existing test instance.
- [ ] Prepare and approve the launch through MCP; verify instance and work request states, compartment, shape, subnet, and public-IP absence.
- [ ] If approved, test a reversible metadata update and a safe lifecycle action; do not stop/start if doing so risks the existing test instance or availability.
- [ ] Terminate only the instance created by this test; wait for termination and inspect boot-volume/resource residue and billing status.
- [ ] Record elapsed runtime and estimated charges; an Always Free eligible shape/quota is not a guarantee of zero cost.

## 8. Managed-service and broader write surfaces — potentially material cost; opt-in per service

- [ ] For each additional write-capable surface, document required prerequisites, expected charge drivers, expected provisioning time, teardown dependencies, and recovery if deletion fails before enabling the test.
- [ ] Test only in disposable, isolated resources with an explicit budget and cleanup owner. Prioritize reversible metadata/rule changes before provisioning services.
- [ ] Do not provision databases, OKE, Functions, load balancers, KMS resources, or other billable services without service-specific approval and cost estimate.
- [ ] Verify asynchronous work request completion and dependent-resource cleanup; check OCI billing/cost views after teardown.

## 9. Release evidence and sign-off

- [ ] Attach local test output, inventory/packaging validation, MCP protocol evidence, live read/write results, and cleanup confirmation to the release record.
- [ ] List untested operations and permission gaps explicitly; no unsupported operation is counted as tested.
- [ ] Confirm no test resources remain, or record each approved retained resource, owner, reason, and expected ongoing cost.
- [ ] Release only when all required low-cost gates pass, all enabled write surfaces have explicit coverage or documented deferral, and security/scope checks pass.

## Live-test controls

The existing live test is gated by `OCI_MCP_LIVE_TEST=1`; writes additionally require `OCI_MCP_LIVE_TEST_WRITES=1`. It expects `OCI_MCP_TEST_TENANCY`, `OCI_MCP_TEST_REGION`, `OCI_MCP_TEST_COMPARTMENT`, and `OCI_MCP_TEST_READ_PROFILE`; write runs also require `OCI_MCP_TEST_WRITE_PROFILE`. Never put secrets in this checklist or test output.

## Execution log

- [x] Local Go tests: `go test ./...` from `go/` passed (cmd inventory, approval, inventory, and server packages; MCP CLI has no standalone test files). No OCI calls or resource charges were made.
- [x] Re-ran `go test ./...`, `go vet ./...`, and `gofmt -d ./cmd ./internal`; all passed. Re-ran inventory validation (8,383 OCI SDK operations) and plugin package validation; both passed.
- [x] Live read acceptance passed with `DEFAULT` scoped to the dedicated test compartment: `core.ComputeClient.ListInstances`, `core.VirtualNetworkClient.ListVcns`, and `objectstorage.ObjectStorageClient.ListBuckets` returned successfully through MCP `execute`.
- [x] Expanded live read acceptance through MCP: 19 representative reads across service families passed, including identity, compute images/shapes, block volumes, OKE clusters, databases, Functions applications, KMS vaults, monitoring alarms/metrics/data summaries, both load balancer APIs, Object Storage namespace, and Resource Search. Existing instance details, VNICs, and subnet were read; no public IP was present and subnet public-IP prohibition was true. Writes remained disabled.
- [ ] Child-resource APIs were skipped for lack of parent resources (no bucket, OKE cluster, Functions application, or KMS vault); the test logs each skip. No OCI resources were created; only read requests were made.
- [ ] Live read acceptance with `TEST` remains blocked: OCI authentication succeeds, but the MCP test gets `404 NotAuthorizedOrNotFound` for `core.ComputeClient.ListInstances`; direct compartment get is 404. `DEFAULT` can read the same compartment.
- [ ] Follow-up confirmed the configured compartment identifier parses as an OCID and is accessible with `DEFAULT` (`oci iam compartment get` passed), but `TEST` gets OCI 404 for the same compartment. A tenancy policy granting `agent-testing-group` `manage all-resources` in `test-compartment` exists, yet group membership could not be verified (both profiles receive 404 from user group-list calls). Check membership, identity-domain group reference, and policy propagation. Latest server package coverage is 57.0% statement coverage; operation-by-operation OCI request/response coverage is not established. No resources were created and no resource charges were incurred.
- [ ] Low-cost write test attempted with `DEFAULT` read profile and `TEST` write profile. Bucket create returned `409 BucketAlreadyExists`; direct `GetBucket` using the verified matching DEFAULT/TEST Object Storage namespace returned 404 for the exact generated name. A second direct create probe with a fresh name returned OCI's 409 message stating either the bucket exists or the caller is not authorized. This confirms a permissions failure is a viable root cause, not evidence that the generated bucket exists. VCN create returned `404 NotAuthorizedOrNotFound`. No create succeeded, no cleanup action was needed, and resource spend remains $0. The `TEST` principal lacks the permissions needed to pass live writes.
- [x] 2026-11-19 live read suite rerun from `go/` with `DEFAULT`, the configured dedicated compartment, and its tenancy/region: passed through MCP. The required list surfaces and 17 representative operations passed; instance → VNIC → subnet checks confirmed no public IP and public-IP prohibition. Object, OKE node-pool, Functions, and KMS-key child reads skipped for absent parent resources. Work request lookup still requires an available work request ID. The read run created no resources; expected resource charge $0 (OCI API request billing not independently priced).
- [x] 2026-11-19 local verification rerun: `go test ./...`, `go vet ./...`, `gofmt -d ./cmd ./internal`, `go run ./cmd/oci-inventory -check` (8,383 SDK operations), and `python3 packaging/oci-mcp-go/validate.py` all passed. No live write flag was enabled.
- [x] 2026-11-19 live low-cost write retry used only the dedicated compartment and TEST write profile after live reads passed. Unique private bucket and private VCN create attempts were rejected (`409 BucketAlreadyExists` and `404 NotAuthorizedOrNotFound`); neither resource was created, therefore no cleanup was needed and estimated resource spend is $0. Server did not expose raw OCI message text. The write principal's authorization remains the blocker.
- [ ] Exploratory mocked adapter execution sent local SDK HTTP requests for the read catalog. 27 adapter calls passed with generic array / route-specific fixtures; 14 failed fixture decoding because OCI endpoints have different response envelopes. KMS `ListKeys` was skipped because its SDK client discovers a separate management endpoint. The temporary harness was removed; this result is a coverage gap, not an OCI/API regression. Build endpoint-specific mocks before marking the full mocked-operation matrix complete.
- [ ] A same-principal read/write attempt was rejected by the server policy before any OCI mutation, confirming that the read and write profiles must resolve to different principals.
- [ ] `go test ./...` and `go run ./cmd/oci-inventory -check` re-run after live acceptance: passed; inventory checked 8,383 SDK operations. `go vet ./...`, `gofmt -d`, and portable plugin validation passed in prior checks.
- [x] Added `go/internal/server/mcp_contract_test.go` for no-cost MCP search and execute contract/error cases, including caller cancellation. Targeted test passed; full `go test ./...`, `go vet ./...`, `go run ./cmd/oci-inventory -check`, `gofmt -d`, and plugin packaging validation passed. Inventory check covered 8,383 SDK operations.
- [x] `TestEverySupportedAdapterIsDiscoverableAndRunnable` passed for all 57 supported IDs: each has an input schema/validator and the expected run or prepare/apply handler, and exact-ID search returns its schema. OCI methods were not invoked.
- [x] `TestEverySupportedOperationAcceptsSchemaGeneratedArguments` generated representative required-field values from each enabled schema; all 57 operation validators accepted them. This validates schema/validator alignment, not OCI call behavior.
- [x] Added `runtime_test.go` policy parsing cases; valid read-only and complete write policies pass, and invalid/oversized/malformed/incomplete policies are rejected. Latest `go test ./...`, `go vet ./...`, and server coverage run passed (51.2%).
- [x] Synthetic OCI profile tests passed for valid tenancy/region binding, missing profile, tenancy mismatch, region mismatch, and disallowed `OCI_REGION` override. Latest full Go suite/vet/gofmt passed; server coverage is 52.2%.
- [x] Synthetic `Open` test passed for rejecting the same OCI user in read and write profiles. Approval tests now explicitly reject altered, malformed, and wrong-key signatures. Latest full Go suite/vet passed; server coverage is 57.0%.
- [x] `TestOCIErrorRedactionAndWriteCertainty` passed: synthetic service error’s secret message is absent from the surfaced error; known 4xx rejections are marked certain. Full Go suite passed.
- [x] `go test -race ./...` passed across all Go packages, including approval-store concurrent claim tests. No OCI calls were made.
- [x] Re-ran `go test -race ./...` after expanding the live read suite and config/approval tests; all packages passed. The live test remained opt-in for this command, so this run made no OCI calls.
- [x] Read-only MCP contract test confirms `prepare` fails with change execution disabled when no write handler is configured; latest `go test ./...`, `go vet ./...`, and inventory check passed.
- [x] Synthetic runtime integration test passed through `Open` → MCP initialize/tools/list/search and read-only prepare rejection without OCI API calls. Latest full `go test ./...`, `go vet ./...`, and `go test -race ./...` passed.
- [x] CLI approval-key tests passed: generated private key is owner-only and matches the printed public key, existing key files are not overwritten, and signing without a controlling terminal is refused. Latest full Go suite, vet, and race detector passed.
- [x] Local PTY test approved a synthetic plan digest and confirmed `sign` rejects a world-readable dummy key before parsing/signing it. No real approval key or OCI request was used.
- [x] Built portable Linux/amd64 plugin package and invoked the bundled `oci-mcp-go catalog`; 58 IDs returned, matching `supported.txt` after excluding the scope pseudo-operation. No OCI calls were made.
- [x] Built all four documented GOOS/GOARCH combinations using `package.sh`; package validations passed and each output contains an executable binary. No OCI calls were made.
