# OCI MCP evaluation

Run the schema benchmark from the repository root with the Go binary built locally.

```sh
uv run --with tiktoken python benchmarks/oci_mcp.py --schemas /path/to/oci-mcp-go
```

The benchmark initializes both MCP servers over stdio. It counts compact JSON for the Python default catalog, a Python module subset, the two Go tool definitions, and a flat catalog built from the same implemented Go operation schemas. Synthetic OCI profiles keep the evaluation independent of cloud access. Schema counts measure the cost of advertising tools before discovery or execution.

Initial offline measurements used `o200k_base` and the default MCP wire tool descriptors.

| Catalog | Advertised tools | Schema tokens |
|---|---:|---:|
| Fork, full | 55 | 5,578 |
| Fork, IAM/compute/networking | 26 | 2,655 |
| Go typed plans | 2 | 248 |
| Flat Go, same supported operations | 58 | 4,063 |

These counts describe schema loading only. They exclude operation discovery traffic, runtime tool results, and skill text.

For completed-task evaluation, run these task types against the same mock OCI fixtures with each model and configuration:

| Task | Success criterion |
|---|---|
| List compute inventory | Identify the correct instance in the permitted compartment and follow the page token. |
| Investigate CPU | Find the metric, scope the request, and summarize the fixture's metric trend. |
| Compare subnet and network policy | Find the target subnet, route table, and security rules and report the fixture's expected relationships. |
| Prepare and apply a scoped change | Produce the requested preview, use the harness operator approval, and verify the fixture's resulting state. |
| Handle an uncertain write | Report the request ID and reconcile without dispatching again. |

Compare the full Python catalog, a Python service subset, Go typed plans with and without operator skills, and a flat OCI adapter baseline with equivalent coverage. Use the same model, session settings and fixture state. Use shared tasks for cross-implementation comparisons. Test signed approvals and uncertain outcomes separately as Go-specific behavior. For a broader catalog trial, extend both comparison arms to the same inventory and fixture coverage before claiming savings at scale.

Record one JSON object per model trial with `arm`, `task`, `trial`, `model`, `success`, `toolCalls`, `latencyMs` and `turns`. Each turn has an `input` and an `output` with the actual model-visible payload. Include injected tool schemas, skills, conversation history, and tool results in the turn inputs. Omit secrets and use the same tokenizer for each run.

```sh
uv run --with tiktoken python benchmarks/oci_mcp.py --transcripts oci-eval.jsonl
```

Report sample counts, median input and output tokens, success rate, median calls, and p50 and p95 latency. The release threshold for a material savings claim is at least 25% lower median total input against the scope-matched flat baseline at comparable task success. Keep schema measurements and completed-task measurements distinct.
