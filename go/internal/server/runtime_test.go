package server

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func writeOCIProfile(t *testing.T, tenancy, region string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "oci-config")
	data := "[TEST]\nuser=user\nfingerprint=00:11:22\ntenancy=" + tenancy + "\nregion=" + region + "\nkey_file=/dev/null\n"
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestReadConfigAcceptsExplicitReadOnlyPolicy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "policy.json")
	data := `{"tenancy":"tenancy","region":"us-phoenix-1","compartments":["compartment"],"operations":["core.ComputeClient.ListInstances"]}`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := readConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Tenancy != "tenancy" || cfg.Region != "us-phoenix-1" || len(cfg.Compartments) != 1 || len(cfg.Operations) != 1 {
		t.Fatalf("parsed policy = %+v", cfg)
	}
}

func TestReadConfigRejectsInvalidOrUnsafePolicies(t *testing.T) {
	valid := `"tenancy":"tenancy","region":"us-phoenix-1","compartments":["compartment"],"operations":["core.ComputeClient.ListInstances"]`
	cases := []struct{ name, data string }{
		{"invalid json", `{`},
		{"trailing object", `{` + valid + `}{}`},
		{"unknown field", `{` + valid + `,"secret":"value"}`},
		{"missing tenancy", `{"region":"us-phoenix-1","compartments":["c"],"operations":["x"]}`},
		{"missing region", `{"tenancy":"t","compartments":["c"],"operations":["x"]}`},
		{"missing compartments", `{"tenancy":"t","region":"r","operations":["x"]}`},
		{"missing operations", `{"tenancy":"t","region":"r","compartments":["c"]}`},
		{"empty compartment", `{"tenancy":"t","region":"r","compartments":[" "],"operations":["x"]}`},
		{"write settings without write profile", `{"tenancy":"t","region":"r","compartments":["c"],"operations":["x"],"disableWrites":true}`},
		{"incomplete write settings", `{"tenancy":"t","region":"r","compartments":["c"],"operations":["x"],"writeProfile":"writer"}`},
		{"relative journal", `{"tenancy":"t","region":"r","compartments":["c"],"operations":["x"],"writeProfile":"writer","approvalPublicKey":"key","journal":"journal.db","instanceId":"server"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "policy.json")
			if err := os.WriteFile(path, []byte(tc.data), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := readConfig(path); err == nil {
				t.Fatal("invalid policy was accepted")
			}
		})
	}
	t.Run("empty path", func(t *testing.T) {
		if _, err := readConfig(""); err == nil {
			t.Fatal("empty policy path was accepted")
		}
	})
	t.Run("oversized policy", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "policy.json")
		data := `{"tenancy":"t","region":"r","compartments":["c"],"operations":["x"],"padding":"` + strings.Repeat("x", (64<<10)+1) + `"}`
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := readConfig(path); err == nil {
			t.Fatal("oversized policy was accepted")
		}
	})
}

func TestReadConfigAcceptsCompleteWritePolicy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "policy.json")
	data := `{"tenancy":"tenancy","region":"us-phoenix-1","compartments":["compartment"],"operations":["objectstorage.ObjectStorageClient.CreateBucket"],"writeProfile":"writer","approvalPublicKey":"public-key","journal":"` + filepath.Join(t.TempDir(), "journal.db") + `","instanceId":"acceptance"}`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readConfig(path); err != nil {
		t.Fatal(err)
	}
}

func TestProviderForBindsProfileToPolicyTenancyAndRegion(t *testing.T) {
	path := writeOCIProfile(t, "tenancy", "US-PHOENIX-1")
	t.Setenv("OCI_REGION", "")
	provider, err := providerFor(path, "TEST", Config{Tenancy: "tenancy", Region: "us-phoenix-1"})
	if err != nil {
		t.Fatal(err)
	}
	region, err := provider.Region()
	if err != nil || region != "us-phoenix-1" {
		t.Fatalf("provider region = %q, %v", region, err)
	}
	if _, err := providerFor(path, "MISSING", Config{Tenancy: "tenancy", Region: "us-phoenix-1"}); err == nil {
		t.Fatal("missing profile was accepted")
	}
	if _, err := providerFor(path, "TEST", Config{Tenancy: "different", Region: "us-phoenix-1"}); err == nil {
		t.Fatal("profile from another tenancy was accepted")
	}
	if _, err := providerFor(path, "TEST", Config{Tenancy: "tenancy", Region: "eu-frankfurt-1"}); err == nil {
		t.Fatal("profile from another region was accepted")
	}
	t.Setenv("OCI_REGION", "eu-frankfurt-1")
	if _, err := providerFor(path, "TEST", Config{Tenancy: "tenancy", Region: "us-phoenix-1"}); err == nil {
		t.Fatal("environment region override outside policy was accepted")
	}
}

func TestOpenRejectsSameReadAndWritePrincipal(t *testing.T) {
	dir := t.TempDir()
	ociPath := filepath.Join(dir, "oci-config")
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(dir, "test-key.pem")
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	if err := os.WriteFile(keyPath, keyPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	ociData := "[READ]\nuser=shared-user\nfingerprint=00:11:22\ntenancy=tenancy\nregion=us-phoenix-1\nkey_file=" + keyPath + "\n\n[WRITE]\nuser=shared-user\nfingerprint=00:11:22\ntenancy=tenancy\nregion=us-phoenix-1\nkey_file=" + keyPath + "\n"
	if err := os.WriteFile(ociPath, []byte(ociData), 0o600); err != nil {
		t.Fatal(err)
	}
	policyPath := filepath.Join(dir, "policy.json")
	policy := `{"ociConfigFile":"` + ociPath + `","readProfile":"READ","tenancy":"tenancy","region":"us-phoenix-1","compartments":["compartment"],"operations":["objectstorage.ObjectStorageClient.CreateBucket"],"writeProfile":"WRITE","approvalPublicKey":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=","journal":"` + filepath.Join(dir, "journal.db") + `","instanceId":"test-server"}`
	if err := os.WriteFile(policyPath, []byte(policy), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OCI_CONFIG_FILE", "")
	t.Setenv("OCI_PROFILE", "")
	t.Setenv("OCI_REGION", "")
	server, closeStore, err := Open(policyPath)
	if closeStore != nil {
		_ = closeStore()
	}
	if server != nil || err == nil || !strings.Contains(err.Error(), "different principals") {
		t.Fatalf("Open() = server %v, error %v; want principal-separation error", server, err)
	}
}

func TestOpenReadOnlyRuntimeServesMCPWithoutOCIRequests(t *testing.T) {
	dir := t.TempDir()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(dir, "read-key.pem")
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	if err := os.WriteFile(keyPath, keyPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	ociPath := filepath.Join(dir, "oci-config")
	ociData := "[READ]\nuser=read-user\nfingerprint=00:11:22\ntenancy=tenancy\nregion=us-phoenix-1\nkey_file=" + keyPath + "\n"
	if err := os.WriteFile(ociPath, []byte(ociData), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := Config{OCIConfigFile: ociPath, ReadProfile: "READ", Tenancy: "tenancy", Region: "us-phoenix-1", Compartments: []string{"allowed"}, Operations: []string{"core.ComputeClient.ListInstances"}}
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	policyPath := filepath.Join(dir, "policy.json")
	if err := os.WriteFile(policyPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OCI_CONFIG_FILE", "")
	t.Setenv("OCI_PROFILE", "")
	t.Setenv("OCI_REGION", "")
	server, closeStore, err := Open(policyPath)
	if err != nil {
		t.Fatal(err)
	}
	defer closeStore()
	ctx := context.Background()
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer serverSession.Close()
	client, err := mcp.NewClient(&mcp.Implementation{Name: "runtime-test", Version: "1"}, nil).Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	tools, err := client.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 2 {
		t.Fatalf("runtime tools = %+v, %v", tools, err)
	}
	search, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "search", Arguments: map[string]any{"id": "core.ComputeClient.ListInstances"}})
	if err != nil || search.IsError || !containsJSON(search.StructuredContent, "compartmentId") {
		t.Fatalf("runtime search = %+v, %v", search, err)
	}
	prepare, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "execute", Arguments: map[string]any{"mode": "prepare", "steps": []any{}}})
	if err != nil || !prepare.IsError || !containsJSON(prepare.Content, "change execution is disabled") {
		t.Fatalf("runtime read-only prepare = %+v, %v", prepare, err)
	}
}
