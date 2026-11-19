---
name: oci-troubleshoot
description: Diagnose OCI MCP failures and reconcile uncertain plan outcomes without repeating writes.
---

Use `search` to confirm that an operation is enabled and to inspect its exact schema. Use `execute` with `mode: "run"` for scoped read checks, or `mode: "status"` with the known `planId` to inspect a prepared or applied change.

- Preserve the server's error details and OCI request ID when reporting an error. Separate returned facts from possible causes.
- Check the configured operation allowlist, compartment scope, pagination, and required arguments before changing a request.
- After an uncertain write result, check `status` before considering another action. Do not repeat `apply` or prepare a replacement plan until the existing plan's state is understood.
- Never ask for or expose OCI credentials, a private signing key, or a complete credential config file.
- This skill is diagnostic. Do not prepare or apply changes; use `oci-change` when the operator asks to make a change.
