package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/oracle/oci-go-sdk/v65/common"
	"github.com/oracle/oci-go-sdk/v65/core"
)

func TestLaunchInstanceSendsPrivateTypedDetailsAndBoundIdempotencyHeaders(t *testing.T) {
	var launchCalls int
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/subnets/subnet-1"):
			w.Header().Set("etag", "subnet-etag")
			fixtureJSON(w, http.StatusOK, `{"id":"subnet-1","compartmentId":"allowed","vcnId":"vcn-1","cidrBlock":"10.0.1.0/24","prohibitPublicIpOnVnic":true}`)
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/images/image-1"):
			fixtureJSON(w, http.StatusOK, `{"id":"image-1","compartmentId":"allowed","displayName":"Oracle Linux","lifecycleState":"AVAILABLE"}`)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/instances"):
			launchCalls++
			assertHeader(t, r, "opc-request-id", "approved-launch-id")
			assertHeader(t, r, "opc-retry-token", "approved-launch-id")
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode LaunchInstance body: %v", err)
			}
			if body["compartmentId"] != "allowed" || body["displayName"] != "app" || body["shape"] != "VM.Standard.E4.Flex" || body["availabilityDomain"] != "AD-1" {
				t.Errorf("LaunchInstance top-level fields = %#v", body)
			}
			vnic, _ := body["createVnicDetails"].(map[string]any)
			if vnic["subnetId"] != "subnet-1" || vnic["assignPublicIp"] != false {
				t.Errorf("LaunchInstance VNIC details = %#v; want subnet-1 with assignPublicIp=false", vnic)
			}
			shape, _ := body["shapeConfig"].(map[string]any)
			if shape["ocpus"] != float64(2) || shape["memoryInGBs"] != float64(16) {
				t.Errorf("LaunchInstance flex shape config = %#v", shape)
			}
			source, _ := body["sourceDetails"].(map[string]any)
			if source["imageId"] != "image-1" {
				t.Errorf("LaunchInstance source details = %#v", source)
			}
			w.Header().Set("opc-request-id", "service-launch-id")
			w.Header().Set("opc-work-request-id", "work-1")
			fixtureJSON(w, http.StatusOK, `{"id":"instance-new","lifecycleState":"PROVISIONING"}`)
		default:
			t.Errorf("unexpected LaunchInstance fixture request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer endpoint.Close()
	compute := computeFixtureClient(endpoint)
	network := networkFixtureClient(endpoint)
	registry := NewRegistry("tenancy", "region", []string{"allowed"})
	registerComputeWrites(registry, &compute, &network)
	op := registry.operations["core.ComputeClient.LaunchInstance"]
	input := map[string]any{
		"compartmentId":      "allowed",
		"name":               "app",
		"subnetId":           "subnet-1",
		"imageId":            "image-1",
		"shape":              "VM.Standard.E4.Flex",
		"availabilityDomain": "AD-1",
		"ocpus":              2,
		"memoryGb":           16,
	}
	if err := op.validate(input); err != nil {
		t.Fatalf("LaunchInstance input validation: %v", err)
	}
	before, err := op.prepare(context.Background(), input)
	if err != nil {
		t.Fatalf("LaunchInstance prepare: %v", err)
	}
	if before["assignPublicIp"] != false {
		t.Errorf("LaunchInstance preview = %#v; want assignPublicIp=false", before)
	}
	result, err := op.apply(context.Background(), input, before, "approved-launch-id")
	if err != nil {
		t.Fatalf("LaunchInstance apply: %v", err)
	}
	if result["id"] != "instance-new" || result["requestId"] != "service-launch-id" || result["workRequestId"] != "work-1" {
		t.Errorf("LaunchInstance result = %#v", result)
	}
	if launchCalls != 1 {
		t.Errorf("LaunchInstance calls = %d, want one", launchCalls)
	}
}

func TestLaunchInstanceRejectsSubnetFromOtherCompartment(t *testing.T) {
	var launchCalls int
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/subnets/subnet-1") {
			fixtureJSON(w, http.StatusOK, `{"id":"subnet-1","compartmentId":"other","vcnId":"vcn-1","cidrBlock":"10.0.1.0/24","prohibitPublicIpOnVnic":true}`)
			return
		}
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/instances") {
			launchCalls++
		}
		t.Errorf("unexpected LaunchInstance scope-check request: %s %s", r.Method, r.URL.Path)
		http.NotFound(w, r)
	}))
	defer endpoint.Close()
	compute := computeFixtureClient(endpoint)
	network := networkFixtureClient(endpoint)
	registry := NewRegistry("tenancy", "region", []string{"allowed"})
	registerComputeWrites(registry, &compute, &network)
	op := registry.operations["core.ComputeClient.LaunchInstance"]
	input := map[string]any{"compartmentId": "allowed", "name": "app", "subnetId": "subnet-1", "imageId": "image-1", "shape": "VM.Standard.E4.Flex", "availabilityDomain": "AD-1"}
	if _, err := op.prepare(context.Background(), input); err == nil {
		t.Fatal("LaunchInstance accepted a subnet from another compartment")
	}
	if launchCalls != 0 {
		t.Errorf("LaunchInstance mutation calls = %d, want 0", launchCalls)
	}
}

func TestTerminateInstancePreservesVolumesAndBindsRequestID(t *testing.T) {
	var terminateCalls int
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/instances/instance-1"):
			w.Header().Set("etag", "instance-etag")
			fixtureJSON(w, http.StatusOK, `{"id":"instance-1","compartmentId":"allowed","lifecycleState":"RUNNING"}`)
		case r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/instances/instance-1"):
			terminateCalls++
			assertHeader(t, r, "if-match", "instance-etag")
			assertHeader(t, r, "opc-request-id", "approved-terminate-id")
			if got := r.URL.Query().Get("preserveBootVolume"); got != "true" {
				t.Errorf("preserveBootVolume = %q, want true", got)
			}
			if got := r.URL.Query().Get("preserveDataVolumesCreatedAtLaunch"); got != "true" {
				t.Errorf("preserveDataVolumesCreatedAtLaunch = %q, want true", got)
			}
			w.Header().Set("opc-request-id", "service-terminate-id")
			w.WriteHeader(http.StatusAccepted)
		default:
			t.Errorf("unexpected TerminateInstance fixture request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer endpoint.Close()
	compute := computeFixtureClient(endpoint)
	registry := NewRegistry("tenancy", "region", []string{"allowed"})
	registerComputeWrites(registry, &compute, nil)
	op := registry.operations["core.ComputeClient.TerminateInstance"]
	input := map[string]any{"compartmentId": "allowed", "resourceId": "instance-1"}
	before, err := op.prepare(context.Background(), input)
	if err != nil || before["etag"] != "instance-etag" {
		t.Fatalf("TerminateInstance preview = %#v, %v", before, err)
	}
	result, err := op.apply(context.Background(), input, before, "approved-terminate-id")
	if err != nil {
		t.Fatalf("TerminateInstance apply: %v", err)
	}
	if result["id"] != "instance-1" || result["requestId"] != "service-terminate-id" {
		t.Errorf("TerminateInstance result = %#v", result)
	}
	if terminateCalls != 1 {
		t.Errorf("TerminateInstance calls = %d, want one", terminateCalls)
	}
}

func TestCreateSubnetUsesScopedVCNPrivateFlagsTypedFieldsAndBoundIdempotencyHeaders(t *testing.T) {
	var createCalls int
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/vcns/vcn-1"):
			w.Header().Set("etag", "vcn-etag")
			fixtureJSON(w, http.StatusOK, `{"id":"vcn-1","compartmentId":"allowed","cidrBlocks":["10.0.0.0/16"]}`)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/subnets"):
			createCalls++
			assertHeader(t, r, "opc-request-id", "approved-subnet-create-id")
			assertHeader(t, r, "opc-retry-token", "approved-subnet-create-id")
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode CreateSubnet body: %v", err)
			}
			if body["compartmentId"] != "allowed" || body["vcnId"] != "vcn-1" || body["displayName"] != "app-private" || body["cidrBlock"] != "10.0.1.0/24" {
				t.Errorf("CreateSubnet typed fields = %#v", body)
			}
			if body["prohibitPublicIpOnVnic"] != true || body["prohibitInternetIngress"] != true {
				t.Errorf("CreateSubnet privacy flags = %#v", body)
			}
			w.Header().Set("opc-request-id", "service-subnet-create-id")
			fixtureJSON(w, http.StatusOK, `{"id":"subnet-new","compartmentId":"allowed","lifecycleState":"AVAILABLE"}`)
		default:
			t.Errorf("unexpected CreateSubnet fixture request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer endpoint.Close()
	network := networkFixtureClient(endpoint)
	registry := NewRegistry("tenancy", "region", []string{"allowed"})
	registerNetworkWrites(registry, &network)
	op := registry.operations["core.VirtualNetworkClient.CreateSubnet"]
	input := map[string]any{"compartmentId": "allowed", "name": "app-private", "vcnId": "vcn-1", "cidr": "10.0.1.0/24"}
	if err := op.validate(input); err != nil {
		t.Fatalf("CreateSubnet input validation: %v", err)
	}
	before, err := op.prepare(context.Background(), input)
	if err != nil || before["publicIp"] != false || before["internetIngress"] != false {
		t.Fatalf("CreateSubnet preview = %#v, %v", before, err)
	}
	result, err := op.apply(context.Background(), input, before, "approved-subnet-create-id")
	if err != nil {
		t.Fatalf("CreateSubnet apply: %v", err)
	}
	if result["id"] != "subnet-new" || result["requestId"] != "service-subnet-create-id" || createCalls != 1 {
		t.Errorf("CreateSubnet result = %#v, calls = %d", result, createCalls)
	}
}

func TestCreateSubnetRejectsVCNFromOtherCompartment(t *testing.T) {
	var createCalls int
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/vcns/vcn-1") {
			fixtureJSON(w, http.StatusOK, `{"id":"vcn-1","compartmentId":"other","cidrBlocks":["10.0.0.0/16"]}`)
			return
		}
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/subnets") {
			createCalls++
		}
		t.Errorf("unexpected CreateSubnet scope-check request: %s %s", r.Method, r.URL.Path)
		http.NotFound(w, r)
	}))
	defer endpoint.Close()
	network := networkFixtureClient(endpoint)
	registry := NewRegistry("tenancy", "region", []string{"allowed"})
	registerNetworkWrites(registry, &network)
	op := registry.operations["core.VirtualNetworkClient.CreateSubnet"]
	input := map[string]any{"compartmentId": "allowed", "name": "app-private", "vcnId": "vcn-1", "cidr": "10.0.1.0/24"}
	if _, err := op.prepare(context.Background(), input); err == nil {
		t.Fatal("CreateSubnet accepted a VCN from another compartment")
	}
	if createCalls != 0 {
		t.Errorf("CreateSubnet mutation calls = %d, want 0", createCalls)
	}
}

func TestDeleteSubnetUsesExactResourceETagAndBoundRequestID(t *testing.T) {
	var deleteCalls int
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/subnets/subnet-1"):
			w.Header().Set("etag", "subnet-etag")
			fixtureJSON(w, http.StatusOK, `{"id":"subnet-1","compartmentId":"allowed","vcnId":"vcn-1","cidrBlock":"10.0.1.0/24"}`)
		case r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/subnets/subnet-1"):
			deleteCalls++
			assertHeader(t, r, "if-match", "subnet-etag")
			assertHeader(t, r, "opc-request-id", "approved-subnet-delete-id")
			w.Header().Set("opc-request-id", "service-subnet-delete-id")
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected DeleteSubnet fixture request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer endpoint.Close()
	network := networkFixtureClient(endpoint)
	registry := NewRegistry("tenancy", "region", []string{"allowed"})
	registerNetworkWrites(registry, &network)
	op := registry.operations["core.VirtualNetworkClient.DeleteSubnet"]
	input := map[string]any{"compartmentId": "allowed", "resourceId": "subnet-1"}
	before, err := op.prepare(context.Background(), input)
	if err != nil || before["etag"] != "subnet-etag" {
		t.Fatalf("DeleteSubnet preview = %#v, %v", before, err)
	}
	result, err := op.apply(context.Background(), input, before, "approved-subnet-delete-id")
	if err != nil {
		t.Fatalf("DeleteSubnet apply: %v", err)
	}
	if result["id"] != "subnet-1" || result["requestId"] != "service-subnet-delete-id" || result["state"] != "deleteAccepted" || deleteCalls != 1 {
		t.Errorf("DeleteSubnet result = %#v, calls = %d", result, deleteCalls)
	}
}

func computeFixtureClient(endpoint *httptest.Server) core.ComputeClient {
	return core.ComputeClient{BaseClient: common.BaseClient{Host: endpoint.URL, UserAgent: "oci-mcp-test", HTTPClient: endpoint.Client(), Signer: testSigner{}}}
}

func networkFixtureClient(endpoint *httptest.Server) core.VirtualNetworkClient {
	return core.VirtualNetworkClient{BaseClient: common.BaseClient{Host: endpoint.URL, UserAgent: "oci-mcp-test", HTTPClient: endpoint.Client(), Signer: testSigner{}}}
}

func fixtureJSON(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(body))
}

func assertHeader(t *testing.T, r *http.Request, name, want string) {
	t.Helper()
	if got := r.Header.Get(name); got != want {
		t.Errorf("%s = %q, want %q", name, got, want)
	}
}
