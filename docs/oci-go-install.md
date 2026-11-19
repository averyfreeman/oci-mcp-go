# Install and configure the local OCI Go MCP server

The Go server is distributed as a portable local plugin with a platform-specific executable. It uses MCP over stdio, so the host starts one local process. The plugin launches `oci-mcp-go` with no command-line arguments.

The manifests use the [portable Agent Plugins package format](https://developers.openai.com/plugins/build/plugins) and its [stdio MCP configuration](https://agent-plugins.org/plugin-authors/mcp-servers).

The Go release workflow stores build artifacts in GitHub Actions. To use one locally, extract the artifact and follow the project installation steps below.

## Build a local plugin package

Requirements: Go 1.26.11 or later, Python 3, and a supported `GOOS` / `GOARCH` pair: `linux` or `darwin`, with `amd64` or `arm64`.

From the repository root:

```sh
packaging/oci-mcp-go/package.sh "$(go env GOOS)" "$(go env GOARCH)" "$PWD/dist/oci-mcp-go"
python3 packaging/oci-mcp-go/validate.py --package dist/oci-mcp-go --require-binary
```

The package directory contains the portable `plugin.json` and `mcp.json`, operator skills, license notices, and the matching native binary under `bin/`.

For a local CI build, the `Go release build artifacts` workflow supports manual dispatch and `go-v*` tags. It builds Linux and macOS binaries for amd64 and arm64, then uploads each plugin archive and SHA-256 file as a workflow artifact. No GitHub Release is created.

To use a workflow build, download the artifact named `oci-mcp-go-<GOOS>-<GOARCH>` from that workflow run, verify the archive against its `.sha256` file, and extract it. For example, on Linux:

```sh
sha256sum -c oci-mcp-go-linux-amd64.tar.gz.sha256
tar -xzf oci-mcp-go-linux-amd64.tar.gz
```

Use `shasum -a 256 -c` on macOS with its matching archive.

## Configure OCI access and policy

Keep OCI credentials in OCI profile and key files. Set `ociConfigFile` and `readProfile` in the policy for a non-default location or named profile. The defaults are `~/.oci/config` and `DEFAULT`. For direct stdio use, `OCI_CONFIG_FILE` and `OCI_PROFILE` can override those values. An available `OCI_REGION` override must match the policy region.

Create a separate policy JSON file. For Codex, use `~/.config/oci-mcp-go/config.json` on Linux (or `$XDG_CONFIG_HOME/oci-mcp-go/config.json` if configured) and `~/Library/Application Support/oci-mcp-go/config.json` on macOS.

```json
{
  "tenancy": "ocid1.tenancy.oc1..REPLACE_ME",
  "region": "us-ashburn-1",
  "compartments": [
    "ocid1.compartment.oc1..REPLACE_ME"
  ],
  "operations": [
    "core.ComputeClient.ListInstances"
  ]
}
```

A direct stdio client can override this location with `OCI_MCP_CONFIG`. Codex may filter ambient OCI variables, so put the policy and profile settings in the default file for plugin installs. `operations` is an explicit allowlist: list supported IDs with `oci-mcp-go catalog` and add only the operations needed. At runtime, `search` shows the enabled subset. The `compartments` list bounds the server's target scope. The sample enables one read operation. At startup, the server checks that configured operation IDs are available.

For a named profile, set `readProfile` to a section name in the OCI config file, for example `PROD`. Read-only mode is the default. To enable writes, configure all of `writeProfile`, `approvalPublicKey`, `journal`, and `instanceId` together. Set `writeProfile` to the name of a separate principal’s profile in the OCI configuration file.

For an explicitly enabled write workflow, add the write profile, the base64-encoded Ed25519 public key that verifies operator signatures, a local journal path, and a stable operator-chosen `instanceId`. Choose a distinct local `instanceId` for each server journal.

```json
{
  "tenancy": "ocid1.tenancy.oc1..REPLACE_ME",
  "region": "us-ashburn-1",
  "compartments": ["ocid1.compartment.oc1..REPLACE_ME"],
  "operations": ["core.ComputeClient.ListInstances"],
  "writeProfile": "PROD-WRITES",
  "approvalPublicKey": "<base64-ed25519-public-key>",
  "journal": "/var/lib/oci-mcp-go/journal.sqlite",
  "instanceId": "prod-us-ashburn-operator-a"
}
```

Enable specific writes by adding their exact IDs from `oci-mcp-go catalog` to `operations`.

The `approvalPublicKey` is public material. Keep the corresponding signing key in a protected local file, outside the plugin package, and never include it in `OCI_MCP_CONFIG`, a tool call, or a plugin manifest. Create a key pair locally with:

```text
oci-mcp-go keygen PRIVATE_KEY_FILE
```

This writes the private key to the requested file and prints the public key for `approvalPublicKey`. The sign command accepts a file containing base64-encoded raw Ed25519 private-key bytes, shows the exact plan preview, and requires the operator to type the plan digest before signing:

```text
oci-mcp-go sign PLAN_FILE PRIVATE_KEY_FILE
```

Only sign a prepared plan after reviewing its exact target and digest. Only apply a plan after the operator explicitly approves that plan. Set `disableWrites: true` to block prepares and applies while retaining the write configuration needed for `status` checks. Use `execute` mode `status` to reconcile an uncertain outcome before any retry.

## Use the local plugin

The built directory is a portable plugin source. For a repo-scoped Codex setup, copy the package into the project and add it to a repo marketplace. From the project root:

```sh
mkdir -p plugins
cp -R /absolute/path/to/oci-mcp-go plugins/oci-mcp-go
mkdir -p .agents/plugins .codex
```

Create `.agents/plugins/marketplace.json`:

```json
{
  "name": "oci-go-local",
  "interface": { "displayName": "OCI Go local" },
  "plugins": [
    {
      "name": "oci-mcp-go",
      "source": { "source": "local", "path": "./plugins/oci-mcp-go" },
      "policy": { "installation": "AVAILABLE", "authentication": "ON_INSTALL" },
      "category": "Developer Tools"
    }
  ]
}
```

In `.codex/config.toml`, enable it for the trusted project:

```toml
[plugins."oci-mcp-go@oci-go-local"]
enabled = true
```

After configuring the default policy file, restart the host and verify that the `oci` server exposes `search` and `execute`. Keep the marketplace and enablement in the project.

To check discovery in Codex CLI without persisting a marketplace registration, run from the project root:

```sh
codex -c "marketplaces.oci-go-local.source=\"$PWD\"" \
  -c 'marketplaces.oci-go-local.source_type="local"' \
  plugin list --available --json --marketplace oci-go-local
```

These `-c` overrides apply to this command. Look for `oci-mcp-go@oci-go-local` with the path `./plugins/oci-mcp-go` in the JSON output.

The portable `mcp.json` starts `./bin/oci-mcp-go` over stdio from the plugin root. It uses the local policy to find the OCI profile. For manual MCP configuration, point the client directly at the absolute binary path and use its stdio environment settings if needed.

## Verify without connecting to OCI

Validate skills, manifests, and package layout without launching the server or making OCI requests:

```sh
python3 packaging/oci-mcp-go/sync_skills.py --check
python3 packaging/oci-mcp-go/validate.py
```

For an assembled package, include `--package PATH --require-binary` to check that the manifest points to the packaged binary.

See the [operations guide](oci-go-operations.md) for least-privilege profiles, sample workflows, and recovery.
