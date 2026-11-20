package server

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type contractArgs struct {
	Value string `json:"value"`
}

func TestMCPContractSearchAndExecuteFailures(t *testing.T) {
	r := NewRegistry("tenancy", "region", []string{"allowed"})
	add(r, operation{ID: "compute.ListThings", Area: "compute", Class: "read", Summary: "List compute things", Fields: []string{"items"}},
		func(_ context.Context, _ contractArgs) (map[string]any, error) {
			return map[string]any{"items": []any{}}, nil
		})
	add(r, operation{ID: "compute.Fail", Area: "compute", Class: "read", Summary: "Fail compute read"},
		func(_ context.Context, _ struct{}) (map[string]any, error) { return nil, context.DeadlineExceeded })
	add(r, operation{ID: "compute.Large", Area: "compute", Class: "read", Summary: "Large compute read"},
		func(_ context.Context, _ struct{}) (map[string]any, error) {
			return map[string]any{"payload": strings.Repeat("x", maxResultBytes)}, nil
		})
	entered := make(chan struct{}, 1)
	add(r, operation{ID: "compute.Block", Area: "compute", Class: "read", Summary: "Wait for caller cancellation"},
		func(ctx context.Context, _ struct{}) (map[string]any, error) {
			entered <- struct{}{}
			<-ctx.Done()
			return nil, ctx.Err()
		})
	server, err := NewMCP(r, nil)
	if err != nil {
		t.Fatal(err)
	}
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(context.Background(), serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer serverSession.Close()
	client, err := mcp.NewClient(&mcp.Implementation{Name: "contract-test", Version: "1"}, nil).Connect(context.Background(), clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	byArea, err := client.CallTool(context.Background(), &mcp.CallToolParams{Name: "search", Arguments: map[string]any{"area": "COMPUTE", "class": "read", "limit": 25}})
	if err != nil || byArea.IsError || !containsJSON(byArea.StructuredContent, "compute.ListThings") || containsJSON(byArea.StructuredContent, "inputSchema") {
		t.Fatalf("area search = %+v, %v", byArea, err)
	}
	unsupported, err := client.CallTool(context.Background(), &mcp.CallToolParams{Name: "search", Arguments: map[string]any{"availability": "unsupported"}})
	if err != nil || unsupported.IsError || containsJSON(unsupported.StructuredContent, "compute.ListThings") {
		t.Fatalf("unsupported search = %+v, %v", unsupported, err)
	}
	unknownLookup, err := client.CallTool(context.Background(), &mcp.CallToolParams{Name: "search", Arguments: map[string]any{"id": "oci.Unknown.Operation"}})
	if err != nil || unknownLookup.IsError || containsJSON(unknownLookup.StructuredContent, "oci.Unknown.Operation") {
		t.Fatalf("unknown lookup = %+v, %v", unknownLookup, err)
	}
	call := func(operation string, arguments map[string]any) (*mcp.CallToolResult, error) {
		return client.CallTool(context.Background(), &mcp.CallToolParams{Name: "execute", Arguments: map[string]any{"mode": "run", "steps": []any{map[string]any{"id": "step", "operation": operation, "arguments": arguments}}}})
	}
	empty, err := call("compute.ListThings", map[string]any{"value": "ok"})
	if err != nil || empty.IsError || !containsJSON(empty.StructuredContent, `"items":[]`) {
		t.Fatalf("empty result = %+v, %v", empty, err)
	}
	unknown, err := call("oci.Unknown.Operation", map[string]any{})
	if err != nil || !unknown.IsError {
		t.Fatalf("unknown operation = %+v, %v", unknown, err)
	}
	malformed, err := call("compute.ListThings", map[string]any{"notInSchema": true})
	if err != nil || !malformed.IsError {
		t.Fatalf("malformed arguments = %+v, %v", malformed, err)
	}
	readError, err := call("compute.Fail", map[string]any{})
	if err != nil || !readError.IsError {
		t.Fatalf("OCI read error = %+v, %v", readError, err)
	}
	tooLarge, err := call("compute.Large", map[string]any{})
	if err != nil || !tooLarge.IsError || !containsJSON(tooLarge.Content, "64 KiB") {
		t.Fatalf("oversized result = %+v, %v", tooLarge, err)
	}
	prepare, err := client.CallTool(context.Background(), &mcp.CallToolParams{Name: "execute", Arguments: map[string]any{"mode": "prepare", "steps": []any{map[string]any{"id": "write", "operation": "objectstorage.ObjectStorageClient.CreateBucket", "arguments": map[string]any{}}}}})
	if err != nil || !prepare.IsError || !containsJSON(prepare.Content, "change execution is disabled") {
		t.Fatalf("read-only prepare = %+v, %v", prepare, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	type callResult struct {
		result *mcp.CallToolResult
		err    error
	}
	done := make(chan callResult, 1)
	go func() {
		result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "execute", Arguments: map[string]any{"mode": "run", "steps": []any{map[string]any{"id": "blocked", "operation": "compute.Block", "arguments": map[string]any{}}}}})
		done <- callResult{result: result, err: err}
	}()
	<-entered
	cancel()
	select {
	case result := <-done:
		if result.err == nil && (result.result == nil || !result.result.IsError) {
			t.Fatalf("cancelled read returned success: %+v", result.result)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancelled read did not return")
	}
}
