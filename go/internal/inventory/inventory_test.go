package inventory

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestScanUsesSDKOperationSourceAndLeavesUnknownsConservative(t *testing.T) {
	root := t.TempDir()
	writeSource(t, root, "core/compute_client.go", `package core

import (
	"context"
	"net/http"
)

type ComputeClient struct{}
type ListInstancesRequest struct{}
type ListInstancesResponse struct{}
type SubmitJobRequest struct{}
type SubmitJobResponse struct{}
type ListUnknownRequest struct{}
type ListUnknownResponse struct{}

func (client ComputeClient) ListInstances(ctx context.Context, request ListInstancesRequest) (response ListInstancesResponse, err error) {
	return client.listInstances(ctx, request)
}

func (client ComputeClient) listInstances(ctx context.Context, request ListInstancesRequest) (response ListInstancesResponse, err error) {
	_, err = request.HTTPRequest(http.MethodGet, "/instances", nil, nil)
	client.CallWithServiceAndOperationName(ctx, nil, "compute", "ListInstances")
	return
}

func (client ComputeClient) SubmitJob(ctx context.Context, request SubmitJobRequest) (response SubmitJobResponse, err error) {
	return client.submitJob(ctx, request)
}

func (client ComputeClient) submitJob(ctx context.Context, request SubmitJobRequest) (response SubmitJobResponse, err error) {
	_, err = request.HTTPRequest(http.MethodPost, "/jobs", nil, nil)
	client.CallWithServiceAndOperationName(ctx, nil, "compute", "SubmitJob")
	return
}

func (client ComputeClient) ListUnknown(ctx context.Context, request ListUnknownRequest) (response ListUnknownResponse, err error) {
	return client.listUnknown(ctx, request)
}

func (client ComputeClient) listUnknown(ctx context.Context, request ListUnknownRequest) (response ListUnknownResponse, err error) {
	client.CallWithServiceAndOperationName(ctx, nil, "compute", "ListUnknown")
	return
}

func (client ComputeClient) ListNoHelper(ctx context.Context, request ListUnknownRequest) (response ListUnknownResponse, err error) {
	return
}

func (client ComputeClient) SetRegion(region string) {}
`)
	writeSource(t, root, "apmconfig/config_client.go", `package apmconfig

import (
	"context"
	"net/http"
)

type ConfigClient struct{}
type PutDataFileRequest struct{}
type PutDataFileResponse struct{}

func (client ConfigClient) PutDataFile(ctx context.Context, request PutDataFileRequest) (response PutDataFileResponse, err error) {
	return client.putDataFile(ctx, request)
}

func (client ConfigClient) putDataFile(ctx context.Context, request PutDataFileRequest) (response PutDataFileResponse, err error) {
	_, err = request.HTTPRequest(http.MethodPut, "/dataFiles/{dataFileName}", nil, nil)
	client.CallWithDetails(ctx, nil, common.ClientCallDetails{ServiceName: "config", OperationName: "PutDataFile"})
	return
}
`)
	writeSource(t, root, "common/client.go", `package common

type BaseClient struct{}
type OCIRequest interface{}

func (client BaseClient) Call(request OCIRequest) {}
`)

	got, err := Scan(root)
	if err != nil {
		t.Fatalf("Scan returned error: %v", err)
	}
	if len(got) != 5 {
		t.Fatalf("Scan found %d operations, want 5", len(got))
	}

	want := map[string]Operation{
		"core.ComputeClient.ListInstances": {
			ID: "core.ComputeClient.ListInstances", Package: "core", Client: "ComputeClient", Method: "ListInstances",
			Area: "compute", Class: "read", HTTPMethod: "GET", Path: "/instances",
		},
		"core.ComputeClient.SubmitJob": {
			ID: "core.ComputeClient.SubmitJob", Package: "core", Client: "ComputeClient", Method: "SubmitJob",
			Area: "compute", Class: "write", HTTPMethod: "POST", Path: "/jobs",
		},
		"core.ComputeClient.ListUnknown": {
			ID: "core.ComputeClient.ListUnknown", Package: "core", Client: "ComputeClient", Method: "ListUnknown",
			Area: "compute", Class: "unknown", HTTPMethod: "", Path: "",
		},
		"core.ComputeClient.ListNoHelper": {
			ID: "core.ComputeClient.ListNoHelper", Package: "core", Client: "ComputeClient", Method: "ListNoHelper",
			Area: "unknown", Class: "unknown", HTTPMethod: "", Path: "",
		},
		"apmconfig.ConfigClient.PutDataFile": {
			ID: "apmconfig.ConfigClient.PutDataFile", Package: "apmconfig", Client: "ConfigClient", Method: "PutDataFile",
			Area: "config", Class: "write", HTTPMethod: "PUT", Path: "/dataFiles/{dataFileName}",
		},
	}
	for i, operation := range got {
		if i > 0 && got[i-1].ID >= operation.ID {
			t.Fatalf("operations are not sorted by ID: %q before %q", got[i-1].ID, operation.ID)
		}
		if expected, ok := want[operation.ID]; !ok {
			t.Errorf("unexpected operation %q", operation.ID)
		} else {
			if operation.Area != expected.Area || operation.Class != expected.Class || operation.HTTPMethod != expected.HTTPMethod || operation.Path != expected.Path {
				t.Errorf("%s metadata = area %q, class %q, method %q, path %q; want %+v", operation.ID, operation.Area, operation.Class, operation.HTTPMethod, operation.Path, expected)
			}
			if operation.Evidence == "" {
				t.Errorf("%s has no source evidence", operation.ID)
			}
		}
	}
}

func TestApplyStatusesUsesRegistryAndCuratedExclusions(t *testing.T) {
	operations := []Operation{
		{ID: "core.ComputeClient.ListInstances", Class: "read"},
		{ID: "core.ComputeClient.TerminateInstance", Class: "write"},
		{ID: "secrets.SecretsClient.GetSecretBundle", Class: "read"},
	}

	if err := ApplyStatuses(operations, []string{"core.ComputeClient.ListInstances"}); err != nil {
		t.Fatalf("ApplyStatuses returned error: %v", err)
	}
	want := map[string]string{
		"core.ComputeClient.ListInstances":      StatusSupported,
		"core.ComputeClient.TerminateInstance":  StatusDeferred,
		"secrets.SecretsClient.GetSecretBundle": StatusExcluded,
	}
	for _, operation := range operations {
		if operation.Status != want[operation.ID] {
			t.Errorf("%s status = %q, want %q", operation.ID, operation.Status, want[operation.ID])
		}
		if operation.Reason == "" {
			t.Errorf("%s has no status reason", operation.ID)
		}
	}

	if err := ApplyStatuses(operations, []string{"core.ComputeClient.MissingOperation"}); err == nil || !strings.Contains(err.Error(), "MissingOperation") {
		t.Fatalf("unknown supported ID error = %v, want an error naming MissingOperation", err)
	}
	if err := ApplyStatuses(operations, []string{"secrets.SecretsClient.GetSecretBundle"}); err == nil || !strings.Contains(err.Error(), "excluded") {
		t.Fatalf("supported secret retrieval error = %v, want an excluded-operation error", err)
	}
}

func TestCheckArtifactsDetectsDriftAndAcceptsGeneratedFiles(t *testing.T) {
	dir := t.TempDir()
	json := []byte("{\"sdk_version\":\"v65.131.0\"}\n")
	markdown := []byte("# OCI SDK coverage\n")
	if err := os.WriteFile(filepath.Join(dir, "oci-coverage.json"), []byte("stale"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "oci-coverage.md"), markdown, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteArtifacts(dir, json, markdown, true); err == nil || !strings.Contains(err.Error(), "oci-coverage.json") {
		t.Fatalf("WriteArtifacts check error = %v, want stale JSON artifact error", err)
	}
	if err := WriteArtifacts(dir, json, markdown, false); err != nil {
		t.Fatalf("WriteArtifacts generate returned error: %v", err)
	}
	if err := WriteArtifacts(dir, json, markdown, true); err != nil {
		t.Fatalf("WriteArtifacts check returned error for current artifacts: %v", err)
	}
}

func TestReadSupportedAcceptsLineFileAndFlags(t *testing.T) {
	path := filepath.Join(t.TempDir(), "supported.txt")
	content := "# reviewed operations\n core.ComputeClient.ListInstances \n\ncore.ComputeClient.ListInstances\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := ReadSupported(path, []string{"objectstorage.ObjectStorageClient.ListBuckets"})
	if err != nil {
		t.Fatalf("ReadSupported returned error: %v", err)
	}
	want := []string{
		"core.ComputeClient.ListInstances",
		"objectstorage.ObjectStorageClient.ListBuckets",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("ReadSupported = %q, want %q", got, want)
	}

	if err := os.WriteFile(path, []byte("core.ComputeClient.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadSupported(path, nil); err == nil || !strings.Contains(err.Error(), "line 1") {
		t.Fatalf("malformed supported file error = %v, want line number", err)
	}
}

func TestRenderMarkdownSummarizesAreasAndPointsToSearchableCatalog(t *testing.T) {
	catalog := Catalog{
		SDKVersion: "v65.131.0",
		Operations: []Operation{
			{ID: "core.ComputeClient.ListInstances", Package: "core", Client: "ComputeClient", FunctionalArea: AreaCompute, Area: "compute", Class: ClassRead, Status: StatusSupported, Reason: "registered"},
			{ID: "core.ComputeClient.UpdateInstance", Package: "core", Client: "ComputeClient", FunctionalArea: AreaCompute, Area: "compute", Class: ClassWrite, Status: StatusDeferred, Reason: "not registered"},
		},
	}
	markdown := string(RenderMarkdown(catalog))
	if !strings.Contains(markdown, "| compute | 2 | 1 | 1 | 0 | 1 | 1 | 0 |") {
		t.Fatalf("Markdown service matrix is missing the hand-checked compute counts:\n%s", markdown)
	}
	if !strings.Contains(markdown, "| compute/capacity | 1 | 2 | 1 | 1 | 0 | 1 | 1 | 0 |") {
		t.Fatalf("Markdown functional-area matrix is missing the hand-checked compute counts:\n%s", markdown)
	}
	if !strings.Contains(markdown, "Search the full catalog in `oci-coverage.json` with") {
		t.Fatalf("Markdown does not point readers to the searchable catalog:\n%s", markdown)
	}
	if !strings.Contains(markdown, "reviewed POST query operations are classified read") || !strings.Contains(markdown, "class_evidence") {
		t.Fatalf("Markdown does not explain the reviewed POST query classifications:\n%s", markdown)
	}
	if strings.Contains(markdown, "| core.ComputeClient.ListInstances |") {
		t.Fatal("Markdown duplicates operation rows already present in the full JSON catalog")
	}
}

func TestAssignFunctionalAreasClassifiesCrossDomainClientsAndRejectsNewPackages(t *testing.T) {
	operations := []Operation{
		{ID: "core.ComputeClient.ListInstances", Package: "core", Client: "ComputeClient"},
		{ID: "core.VirtualNetworkClient.ListVcns", Package: "core", Client: "VirtualNetworkClient"},
		{ID: "core.BlockstorageClient.ListVolumes", Package: "core", Client: "BlockstorageClient"},
		{ID: "identity.IdentityClient.ListCompartments", Package: "identity", Client: "IdentityClient"},
	}
	if err := AssignFunctionalAreas(operations); err != nil {
		t.Fatalf("AssignFunctionalAreas returned error: %v", err)
	}
	want := map[string]string{
		"core.ComputeClient.ListInstances":         AreaComputeCapacity,
		"core.VirtualNetworkClient.ListVcns":       AreaNetworkingEdge,
		"core.BlockstorageClient.ListVolumes":      AreaStorage,
		"identity.IdentityClient.ListCompartments": AreaTenancyIAM,
	}
	for _, operation := range operations {
		if operation.FunctionalArea != want[operation.ID] {
			t.Errorf("%s functional area = %q, want %q", operation.ID, operation.FunctionalArea, want[operation.ID])
		}
	}

	unknown := []Operation{{ID: "newservice.Client.ListThings", Package: "newservice", Client: "Client"}}
	if err := AssignFunctionalAreas(unknown); err == nil || !strings.Contains(err.Error(), "newservice") {
		t.Fatalf("unknown SDK package error = %v, want error naming newservice", err)
	}
	unknownCoreClient := []Operation{{ID: "core.NewClient.ListThings", Package: "core", Client: "NewClient"}}
	if err := AssignFunctionalAreas(unknownCoreClient); err == nil || !strings.Contains(err.Error(), "core.NewClient") {
		t.Fatalf("unknown core client error = %v, want error naming core.NewClient", err)
	}
}

func TestClassifyOperationsKeepsPOSTQueriesReadAndRejectsSourceDrift(t *testing.T) {
	operations := []Operation{
		{ID: "monitoring.MonitoringClient.ListMetrics", HTTPMethod: "POST", Evidence: "monitoring/monitoring_client.go:100; HTTP POST"},
		{ID: "monitoring.MonitoringClient.SummarizeMetricsData", HTTPMethod: "POST", Evidence: "monitoring/monitoring_client.go:200; HTTP POST"},
		{ID: "resourcesearch.ResourceSearchClient.SearchResources", HTTPMethod: "POST", Evidence: "resourcesearch/resource_search_client.go:50; HTTP POST"},
		{ID: "core.ComputeClient.LaunchInstance", HTTPMethod: "POST", Evidence: "core/core_compute_client.go:10; HTTP POST"},
		{ID: "core.ComputeClient.ListInstances", HTTPMethod: "GET", Evidence: "core/core_compute_client.go:20; HTTP GET"},
		{ID: "future.Client.NewMethod", HTTPMethod: "TRACE", Evidence: "future/client.go:1; HTTP TRACE"},
	}
	if err := ClassifyOperations(operations); err != nil {
		t.Fatalf("ClassifyOperations returned error: %v", err)
	}
	want := map[string]string{
		"monitoring.MonitoringClient.ListMetrics":             ClassRead,
		"monitoring.MonitoringClient.SummarizeMetricsData":    ClassRead,
		"resourcesearch.ResourceSearchClient.SearchResources": ClassRead,
		"core.ComputeClient.LaunchInstance":                   ClassWrite,
		"core.ComputeClient.ListInstances":                    ClassRead,
		"future.Client.NewMethod":                             ClassUnknown,
	}
	for _, operation := range operations {
		if operation.Class != want[operation.ID] {
			t.Errorf("%s class = %q, want %q", operation.ID, operation.Class, want[operation.ID])
		}
		if operation.ClassEvidence == "" {
			t.Errorf("%s has no class evidence", operation.ID)
		}
	}
	for _, id := range []string{
		"monitoring.MonitoringClient.ListMetrics",
		"monitoring.MonitoringClient.SummarizeMetricsData",
		"resourcesearch.ResourceSearchClient.SearchResources",
	} {
		for _, operation := range operations {
			if operation.ID == id && !strings.Contains(operation.ClassEvidence, "reviewed read override") {
				t.Errorf("%s class evidence = %q, want reviewed read override", id, operation.ClassEvidence)
			}
		}
	}

	drift := []Operation{{ID: "monitoring.MonitoringClient.ListMetrics", HTTPMethod: "GET", Evidence: "changed source method"}}
	if err := ClassifyOperations(drift); err == nil || !strings.Contains(err.Error(), "expects HTTP POST") {
		t.Fatalf("classification drift error = %v, want expected HTTP POST error", err)
	}
}

func writeSource(t *testing.T, root, name, source string) {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
}
