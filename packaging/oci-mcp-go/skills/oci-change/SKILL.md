---
name: oci-change
description: Prepare, review, sign, apply, and reconcile an operator-approved OCI change.
---

Use this workflow for OCI writes. A request to plan or explain a change does not authorize applying it.

1. Use `search` to find the exact enabled write operation and inspect its schema. Confirm the configured compartment and target.
2. Call `execute` with `mode: "prepare"` and steps containing the exact operation, target, and arguments. Do not fill missing values from guesses or broaden the request.
3. Review the returned plan's target, changes, and digest with the operator. Stop if the plan differs from the requested outcome.
4. Only after the operator explicitly approves that exact plan, sign its plan file locally with `oci-mcp-go sign PLAN_FILE PRIVATE_KEY_FILE`. The command shows the exact preview and requires typing the digest before signing. The key file contains base64-encoded raw Ed25519 private-key bytes; never read, print, upload, or send it to an MCP tool.
5. If a key pair is needed, `oci-mcp-go keygen PRIVATE_KEY_FILE` writes the private key locally and prints its public key. Keep the private key outside the plugin package.
6. Call `execute` with `{ "mode": "apply", "planId": "<prepared-plan-id>", "signature": "<operator-signature>" }` only after explicit approval of the reviewed plan.
7. If dispatch or outcome is uncertain, call `execute` with `{ "mode": "status", "planId": "<prepared-plan-id>" }` before considering a retry. Report the exact state returned by the server; do not turn an unknown or incomplete outcome into a claim of success.
