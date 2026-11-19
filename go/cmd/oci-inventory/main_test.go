package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunGeneratesAndChecksPinnedCoverageArtifacts(t *testing.T) {
	root := t.TempDir()
	sdkRoot := filepath.Join(root, "sdk")
	writeSource(t, sdkRoot, "core/compute_client.go", `package core

import (
	"context"
	"net/http"
)

type ComputeClient struct{}
type ListInstancesRequest struct{}
type ListInstancesResponse struct{}

func (client ComputeClient) ListInstances(ctx context.Context, request ListInstancesRequest) (response ListInstancesResponse, err error) {
	return client.listInstances(ctx, request)
}

func (client ComputeClient) listInstances(ctx context.Context, request ListInstancesRequest) (response ListInstancesResponse, err error) {
	_, err = request.HTTPRequest(http.MethodGet, "/instances", nil, nil)
	client.CallWithServiceAndOperationName(ctx, nil, "compute", "ListInstances")
	return
}
`)
	supportedPath := filepath.Join(root, "supported.txt")
	if err := os.WriteFile(supportedPath, []byte("core.ComputeClient.ListInstances\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	outputDir := filepath.Join(root, "docs")
	args := []string{"-sdk-root", sdkRoot, "-supported-file", supportedPath, "-out-dir", outputDir}
	if err := run(args, os.Stdout, os.Stderr); err != nil {
		t.Fatalf("run generation returned error: %v", err)
	}

	jsonPath := filepath.Join(outputDir, "oci-coverage.json")
	jsonData, err := os.ReadFile(jsonPath)
	if err != nil {
		t.Fatalf("read generated JSON: %v", err)
	}
	if !strings.Contains(string(jsonData), `"status": "supported"`) {
		t.Fatalf("generated JSON does not show the registered operation as supported: %s", jsonData)
	}

	checkArgs := append(append([]string(nil), args...), "-check")
	if err := run(checkArgs, os.Stdout, os.Stderr); err != nil {
		t.Fatalf("run check returned error for generated artifacts: %v", err)
	}
	if err := os.WriteFile(jsonPath, []byte("stale"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := run(checkArgs, os.Stdout, os.Stderr); err == nil || !strings.Contains(err.Error(), "oci-coverage.json") {
		t.Fatalf("run check error = %v, want stale JSON artifact error", err)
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
