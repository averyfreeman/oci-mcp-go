---
name: oci-discover
description: Discover supported OCI operations and run bounded read-only queries.
---

Use the OCI MCP `search` tool to find operations relevant to the request. Search with `{ "query": "..." }`, then inspect a candidate with `{ "id": "<operation-id>" }` to read its exact input schema and result fields.

For a read, call `execute` with `mode: "run"` and one to ten steps. Use only operation IDs returned by `search` with class `read`, and use only schema-approved arguments and result fields. Keep every compartment within the configured scope and follow returned pagination tokens instead of assuming a result is complete.

```json
{
  "mode": "run",
  "steps": [
    {
      "id": "instances",
      "operation": "core.ComputeClient.ListInstances",
      "arguments": { "compartmentId": "<configured-compartment-ocid>" },
      "fields": ["items", "nextPage", "requestId"]
    }
  ]
}
```

Treat the returned operation list and schemas as authoritative. Do not invent operation IDs, argument names, or field names. Keep steps bounded and request only fields needed for the answer. Never pass credentials or private key material as tool arguments. For a change, use `oci-change`; do not attempt a write through `run`.
