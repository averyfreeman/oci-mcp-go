package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/oracle/oci-go-sdk/v65/common"
	"github.com/oracle/oci-go-sdk/v65/core"
)

func TestInstanceInventoryOverMCP(t *testing.T) {
	requests := make(chan string, 4)
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- r.URL.Query().Get("compartmentId") + "/" + r.URL.Query().Get("limit")
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("opc-next-page", "next")
		_, _ = w.Write([]byte(`[{"id":"instance-1","displayName":"test","lifecycleState":"RUNNING","metadata":{"user_data":"private"}}]`))
	}))
	defer endpoint.Close()
	client := core.ComputeClient{BaseClient: common.BaseClient{Host: endpoint.URL, UserAgent: "oci-mcp-test", HTTPClient: endpoint.Client(), Signer: testSigner{}}}
	ctx := context.Background()
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	registry := NewRegistry("tenancy", "us-ashburn-1", []string{"allowed"})
	RegisterCompute(registry, &client)
	server, err := NewMCP(registry, nil)
	if err != nil {
		t.Fatal(err)
	}
	ss, err := server.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	tools, err := cs.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 2 {
		t.Fatalf("tools = %v, %v", tools, err)
	}
	discovery, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "search", Arguments: map[string]any{"query": "instances"}})
	if err != nil || discovery.IsError || !containsJSON(discovery.StructuredContent, "core.ComputeClient.ListInstances") {
		t.Fatalf("search = %+v, %v", discovery, err)
	}
	lookup, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "search", Arguments: map[string]any{"id": "core.ComputeClient.ListInstances"}})
	if err != nil || lookup.IsError || !containsJSON(lookup.StructuredContent, "compartmentId") {
		t.Fatalf("lookup = %+v, %v", lookup, err)
	}
	run := func(compartment string) (*mcp.CallToolResult, error) {
		return cs.CallTool(ctx, &mcp.CallToolParams{Name: "execute", Arguments: map[string]any{"mode": "run", "steps": []any{map[string]any{"id": "instances", "operation": "core.ComputeClient.ListInstances", "arguments": map[string]any{"compartmentId": compartment}}}}})
	}
	result, err := run("allowed")
	if err != nil || result.IsError || !containsJSON(result.StructuredContent, "instance-1") || !containsJSON(result.StructuredContent, "next") || containsJSON(result.StructuredContent, "private") {
		t.Fatalf("execute = %+v, %v", result.Content[0], err)
	}
	if got := <-requests; got != "allowed/50" {
		t.Fatalf("request = %s", got)
	}
	result, err = run("forbidden")
	if err != nil || !result.IsError || len(requests) != 0 {
		t.Fatalf("forbidden execute = %+v, %v", result, err)
	}
}

type testSigner struct{}

func (testSigner) Sign(*http.Request) error { return nil }

func containsJSON(value any, fragment string) bool {
	raw, _ := json.Marshal(value)
	return json.Valid(raw) && strings.Contains(string(raw), fragment)
}

type sensitiveServiceError struct{}

func (sensitiveServiceError) Error() string           { return "private-key-secret: diagnostic details" }
func (sensitiveServiceError) GetHTTPStatusCode() int  { return http.StatusForbidden }
func (sensitiveServiceError) GetMessage() string      { return "private-key-secret: diagnostic details" }
func (sensitiveServiceError) GetCode() string         { return "NotAuthorizedOrNotFound" }
func (sensitiveServiceError) GetOpcRequestID() string { return "test-request-id" }

func TestOCIErrorRedactionAndWriteCertainty(t *testing.T) {
	serviceErr := sensitiveServiceError{}
	got := serviceError(serviceErr).Error()
	for _, want := range []string{"403", "NotAuthorizedOrNotFound", "test-request-id"} {
		if !strings.Contains(got, want) {
			t.Errorf("redacted service error %q does not contain %q", got, want)
		}
	}
	if strings.Contains(got, "private-key-secret") || strings.Contains(got, "diagnostic details") {
		t.Fatalf("service error leaked sensitive message: %q", got)
	}
	unknown := serviceError(errors.New("private-key-secret"))
	if unknown.Error() != "OCI request could not be completed" {
		t.Fatalf("unknown OCI error = %q", unknown)
	}
	wrapped := writeError(serviceErr)
	var dispatch *dispatchError
	if !errors.As(wrapped, &dispatch) || dispatch.uncertain {
		t.Fatalf("4xx write error certainty = %+v, want known rejection", dispatch)
	}
}

func TestScopedNetworkingDoesNotReturnInstanceMetadata(t *testing.T) {
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"id":"vcn-1","displayName":"test","lifecycleState":"AVAILABLE","cidrBlocks":["10.0.0.0/16"],"freeformTags":{"secret":"tag-secret"}}]`))
	}))
	defer endpoint.Close()
	client := core.VirtualNetworkClient{BaseClient: common.BaseClient{Host: endpoint.URL, UserAgent: "oci-mcp-test", HTTPClient: endpoint.Client(), Signer: testSigner{}}}
	r := NewRegistry("tenancy", "region", []string{"allowed"})
	registerNetworkReads(r, &client)
	result, err := r.read(context.Background(), ExecuteInput{Mode: "run", Steps: []Step{{ID: "vcns", Operation: "core.VirtualNetworkClient.ListVcns", Arguments: map[string]any{"compartmentId": "allowed"}}}})
	if err != nil || !containsJSON(result, "vcn-1") || containsJSON(result, "tag-secret") {
		t.Fatalf("result = %+v, error = %v", result, err)
	}
}

func TestPrepareTagsBindsExactChangeAndRejectsStaleETag(t *testing.T) {
	currentETag := "old"
	mutations := 0
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("etag", currentETag)
		if r.Method == http.MethodPut {
			mutations++
			if r.Header.Get("If-Match") != "old" {
				t.Error("write omitted approved ETag")
			}
			if r.Header.Get("opc-retry-token") != "request-1" {
				t.Error("write omitted retry token")
			}
		}
		_, _ = w.Write([]byte(`{"id":"instance-1","displayName":"test","lifecycleState":"RUNNING","compartmentId":"allowed","freeformTags":{"existing":"keep"}}`))
	}))
	defer endpoint.Close()
	client := core.ComputeClient{BaseClient: common.BaseClient{Host: endpoint.URL, UserAgent: "oci-mcp-test", HTTPClient: endpoint.Client(), Signer: testSigner{}}}
	r := NewRegistry("tenancy", "region", []string{"allowed"})
	registerComputeWrites(r, &client, nil)
	op := r.operations["core.ComputeClient.UpdateInstance"]
	input := map[string]any{"compartmentId": "allowed", "resourceId": "instance-1", "tags": map[string]any{"existing": "value"}}
	if err := op.validate(input); err != nil {
		t.Fatal(err)
	}
	before, err := op.prepare(context.Background(), input)
	if err != nil || before["etag"] != "old" || !containsJSON(before, "keep") {
		t.Fatalf("preview = %v, %v", before, err)
	}
	currentETag = "new"
	_, err = op.apply(context.Background(), input, before, "request-1")
	if err == nil || mutations != 0 {
		t.Fatalf("stale apply = %v, mutations = %d", err, mutations)
	}
	currentETag = "old"
	_, err = op.apply(context.Background(), input, before, "request-1")
	if err != nil || mutations != 1 {
		t.Fatalf("apply = %v, mutations = %d", err, mutations)
	}
}

func TestPrivateNetworkCIDRRejectsPublicAndMixedRanges(t *testing.T) {
	for _, cidr := range []string{"0.0.0.0/0", "8.8.8.0/24", "172.0.0.0/8", "10.0.0.1/24", "::/0"} {
		if _, err := privateCIDR(cidr); err == nil {
			t.Errorf("allowed CIDR %s", cidr)
		}
	}
	if _, err := privateCIDR("10.20.0.0/16"); err != nil {
		t.Fatal(err)
	}
}

func TestVaultManagementEndpointIsConfinedToConfiguredRegion(t *testing.T) {
	allowed := "https://example-management.kms.us-ashburn-1.oraclecloud.com"
	if !validVaultEndpoint(allowed, "us-ashburn-1") {
		t.Fatalf("valid OCI endpoint rejected: %s", allowed)
	}
	for _, endpoint := range []string{
		"http://example-management.kms.us-ashburn-1.oraclecloud.com",
		"https://example-management.kms.us-ashburn-1.oraclecloud.com.evil.example",
		"https://example-management.kms.us-phoenix-1.oraclecloud.com",
		"https://admin@example-management.kms.us-ashburn-1.oraclecloud.com",
		"https://example-crypto.kms.us-ashburn-1.oraclecloud.com",
		"https://example-management.kms.us-ashburn-1.oraclecloud.com:4444",
		"https://example-management.kms.us-ashburn-1.oraclecloud.com/path",
	} {
		if validVaultEndpoint(endpoint, "us-ashburn-1") {
			t.Errorf("accepted %s", endpoint)
		}
	}
}

func TestDefaultPolicyPathUsesUserConfigDirectory(t *testing.T) {
	if got := policyPath("", func() (string, error) { return "/user-config", nil }); got != "/user-config/oci-mcp-go/config.json" {
		t.Fatalf("default policy path = %q", got)
	}
	if got := policyPath("/explicit/policy.json", func() (string, error) { t.Fatal("explicit policy triggered config directory lookup"); return "", nil }); got != "/explicit/policy.json" {
		t.Fatalf("explicit policy path = %q", got)
	}
}

func TestReadReferencesResolveNestedFieldsAndOnlyPastSteps(t *testing.T) {
	r := NewRegistry("tenancy", "region", []string{"allowed"})
	add(r, operation{ID: "test.list", Area: "test", Class: "read", Fields: []string{"items"}},
		func(_ context.Context, _ struct{}) (map[string]any, error) {
			return map[string]any{"items": []any{map[string]any{"id": "resource-1"}}}, nil
		})
	add(r, operation{ID: "test.inspect", Area: "test", Class: "read", Fields: []string{"id"}},
		func(_ context.Context, in scopedID) (map[string]any, error) {
			return map[string]any{"id": in.ResourceID}, nil
		})
	steps := []Step{
		{ID: "list", Operation: "test.list", Arguments: map[string]any{}},
		{ID: "inspect", Operation: "test.inspect", Arguments: map[string]any{"compartmentId": "allowed", "resourceId": map[string]any{"$ref": "list.items.0.id"}}},
	}
	out, err := r.read(context.Background(), ExecuteInput{Mode: "run", Steps: steps})
	if err != nil || out.Steps[1].Result["id"] != "resource-1" {
		t.Fatalf("nested reference: %+v %v", out, err)
	}
	steps[0], steps[1] = steps[1], steps[0]
	if _, err := r.read(context.Background(), ExecuteInput{Mode: "run", Steps: steps}); err == nil {
		t.Fatal("accepted reference to a later step")
	}
}
