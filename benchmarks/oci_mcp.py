"""Measure advertised MCP schemas or summarize completed-task transcripts."""

import argparse
import asyncio
import base64
import json
import os
import statistics
import sys
import tempfile
from collections import defaultdict
from pathlib import Path

import tiktoken
from cryptography.hazmat.primitives import serialization
from cryptography.hazmat.primitives.asymmetric import rsa
from mcp import ClientSession, StdioServerParameters
from mcp.client.stdio import stdio_client


def tokens(encoding, value):
    wire = json.dumps(value, ensure_ascii=False, separators=(",", ":"))
    return len(encoding.encode_ordinary(wire))


async def list_tools(command, args=(), env=None, *, discover=False):
    async with stdio_client(
        StdioServerParameters(command=command, args=list(args), env=env)
    ) as (read, write), ClientSession(read, write) as session:
        await session.initialize()
        advertised = (await session.list_tools()).tools
        tools = [tool.model_dump(by_alias=True, exclude_none=True) for tool in advertised]
        if not discover:
            return tools
        scope = await session.call_tool("execute", {
            "mode": "run", "steps": [{"id": "scope", "operation": "oci.Scope.Current",
                                     "arguments": {}}],
        })
        if scope.isError or scope.structuredContent is None:
            raise ValueError("Go stdio OCI scope smoke call failed")
        flat = []
        page = {}
        while True:
            result = await session.call_tool("search", page)
            payload = result.structuredContent
            if result.isError or payload is None:
                raise ValueError("Go search failed during schema measurement")
            for entry in payload["operations"]:
                detail = await session.call_tool("search", {"id": entry["id"]})
                if detail.isError or detail.structuredContent is None:
                    raise ValueError(f"Go schema lookup failed for {entry['id']}")
                operation = detail.structuredContent["operations"][0]
                flat.append(
                    {
                        "name": operation["id"].replace(".", "_"),
                        "description": operation["summary"],
                        "inputSchema": operation["inputSchema"],
                    }
                )
            if not payload.get("next"):
                return tools, flat
            page = {"after": payload["next"]}


async def schema_counts(binary, encoding):
    operations = (await run_text(binary, "catalog")).splitlines()
    with tempfile.TemporaryDirectory(prefix="oci-mcp-schema-") as tmp:
        root = Path(tmp)
        # The catalog issues zero OCI requests. These are synthetic OCI profiles.
        tenancy = "ocid1.tenancy.oc1..benchmark"
        compartment = "ocid1.compartment.oc1..benchmark"
        key_path = root / "synthetic-signing-key"
        key = rsa.generate_private_key(public_exponent=65537, key_size=2048)
        key_path.write_bytes(key.private_bytes(
            serialization.Encoding.PEM,
            serialization.PrivateFormat.TraditionalOpenSSL,
            serialization.NoEncryption(),
        ))
        key_path.chmod(0o600)
        oci_path = root / "oci-config"
        oci_path.write_text(
            f"[READ]\nuser=ocid1.user.oc1..read\ntenancy={tenancy}\n"
            f"fingerprint=00:00\nkey_file={key_path}\nregion=us-ashburn-1\n"
            f"[WRITE]\nuser=ocid1.user.oc1..write\ntenancy={tenancy}\n"
            f"fingerprint=00:01\nkey_file={key_path}\nregion=us-ashburn-1\n",
            encoding="utf-8",
        )
        policy = root / "policy.json"
        policy.write_text(
            json.dumps(
                {
                    "tenancy": tenancy,
                    "region": "us-ashburn-1",
                    "compartments": [compartment],
                    "operations": operations,
                    "writeProfile": "WRITE",
                    "approvalPublicKey": base64.b64encode(bytes(32)).decode(),
                    "journal": str(root / "journal.db"),
                    "instanceId": "schema-benchmark",
                }
            ),
            encoding="utf-8",
        )
        env = {
            **os.environ,
            "OCI_CONFIG_FILE": str(oci_path),
            "OCI_PROFILE": "READ",
            "OCI_REGION": "us-ashburn-1",
            "OCI_MCP_CONFIG": str(policy),
        }
        go, flat = await list_tools(binary, env=env, discover=True)
        python = await list_tools(sys.executable, ("-m", "oci_mcp", "--enable", "all"))
        subset = await list_tools(
            sys.executable, ("-m", "oci_mcp", "--enable", "iam,compute,networking")
        )
        for name, tools in (("python-full", python), ("python-subset", subset),
                            ("go-typed", go), ("go-flat-equivalent", flat)):
            print(f"{name:<22} {len(tools):>3} tools {tokens(encoding, tools):>7} tokens")


async def run_text(command, *args):
    proc = await asyncio.create_subprocess_exec(
        command, *args, stdout=asyncio.subprocess.PIPE
    )
    output, _ = await proc.communicate()
    if proc.returncode:
        raise RuntimeError(f"{command} exited with {proc.returncode}")
    return output.decode()


def summarize(path, encoding):
    groups = defaultdict(list)
    with path.open(encoding="utf-8") as stream:
        for line in stream:
            if not line.strip():
                continue
            sample = json.loads(line)
            if sample["success"] not in (True, False) or len(sample["turns"]) == 0:
                raise ValueError("each trial needs a success flag and observed model turns")
            groups[sample["arm"]].append(sample)
    manifests = [
        sorted((row["task"], row["trial"], row["model"]) for row in group)
        for group in groups.values()
    ]
    if not manifests or any(manifest != manifests[0] for manifest in manifests):
        raise ValueError("benchmark arms must share the model, tasks and trial IDs")
    for arm, samples in sorted(groups.items()):
        durations = sorted(row["latencyMs"] for row in samples)
        p95 = durations[(95 * len(durations) + 99) // 100 - 1]
        inputs = [sum(tokens(encoding, turn["input"]) for turn in row["turns"]) for row in samples]
        outputs = [sum(tokens(encoding, turn["output"]) for turn in row["turns"]) for row in samples]
        print(json.dumps({
            "arm": arm,
            "trials": len(samples),
            "successRate": sum(row["success"] for row in samples) / len(samples),
            "medianInputTokens": statistics.median(inputs),
            "medianOutputTokens": statistics.median(outputs),
            "medianToolCalls": statistics.median(row["toolCalls"] for row in samples),
            "p50LatencyMs": statistics.median(durations),
            "p95LatencyMs": p95,
        }))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--encoding", default="o200k_base")
    source = parser.add_mutually_exclusive_group(required=True)
    source.add_argument("--schemas", type=Path, metavar="GO_BINARY")
    source.add_argument("--transcripts", type=Path, metavar="JSONL")
    args = parser.parse_args()
    encoding = tiktoken.get_encoding(args.encoding)
    if args.schemas:
        asyncio.run(schema_counts(str(args.schemas.resolve()), encoding))
    else:
        summarize(args.transcripts, encoding)


if __name__ == "__main__":
    main()
