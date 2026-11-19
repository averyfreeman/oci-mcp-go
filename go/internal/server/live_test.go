package server

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sarthak-pansare/oci-mcp-server/go/internal/approval"
)

func TestLiveDedicatedCompartment(t *testing.T) {
	if os.Getenv("OCI_MCP_LIVE_TEST") != "1" {
		t.Skip("set OCI_MCP_LIVE_TEST=1 and configure a dedicated test compartment")
	}
	tenancy := os.Getenv("OCI_MCP_TEST_TENANCY")
	region := os.Getenv("OCI_MCP_TEST_REGION")
	compartment := os.Getenv("OCI_MCP_TEST_COMPARTMENT")
	readProfile := os.Getenv("OCI_MCP_TEST_READ_PROFILE")
	writeProfile := os.Getenv("OCI_MCP_TEST_WRITE_PROFILE")
	write := os.Getenv("OCI_MCP_LIVE_TEST_WRITES") == "1"
	if tenancy == "" || region == "" || compartment == "" || compartment == tenancy || readProfile == "" || (write && writeProfile == "") {
		t.Fatal("required OCI test scope or profiles are missing, or compartment is the tenancy root")
	}
	t.Setenv("OCI_PROFILE", readProfile)
	t.Setenv("OCI_REGION", region)
	operations := []string{"oci.Scope.Current", "core.ComputeClient.ListInstances", "core.VirtualNetworkClient.ListVcns", "core.VirtualNetworkClient.ListSubnets", "objectstorage.ObjectStorageClient.ListBuckets"}
	cfg := Config{Tenancy: tenancy, Region: region, Compartments: []string{compartment}, Operations: operations}
	var signingKey ed25519.PrivateKey
	if write {
		public, private, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		signingKey = private
		cfg.Operations = append(cfg.Operations,
			"objectstorage.ObjectStorageClient.CreateBucket", "objectstorage.ObjectStorageClient.UpdateBucket", "objectstorage.ObjectStorageClient.DeleteBucket",
			"core.VirtualNetworkClient.CreateVcn", "core.VirtualNetworkClient.CreateSubnet", "core.VirtualNetworkClient.GetSubnet",
			"core.VirtualNetworkClient.DeleteSubnet", "core.VirtualNetworkClient.DeleteVcn")
		cfg.WriteProfile = writeProfile
		cfg.ApprovalPublicKey = base64.StdEncoding.EncodeToString(public)
		cfg.InstanceID = "dedicated-acceptance"
		cfg.Journal = filepath.Join(t.TempDir(), "journal.db")
	}
	policy := filepath.Join(t.TempDir(), "config.json")
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(policy, data, 0600); err != nil {
		t.Fatal(err)
	}
	server, closeStore, err := Open(policy)
	if err != nil {
		t.Fatal(err)
	}
	defer closeStore()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer serverSession.Close()
	session, err := mcp.NewClient(&mcp.Implementation{Name: "oci-dedicated-acceptance", Version: "1"}, nil).Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	call := func(input ExecuteInput, out any) error {
		resp, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "execute", Arguments: input})
		if err != nil {
			return err
		}
		if resp.IsError {
			return liveMCPError{content: resp.Content}
		}
		raw, err := json.Marshal(resp.StructuredContent)
		if err != nil {
			return err
		}
		return json.Unmarshal(raw, out)
	}
	read := func(id string, args map[string]any) (map[string]any, error) {
		var result readResult
		err := call(ExecuteInput{Mode: "run", Steps: []Step{{ID: "read", Operation: id, Arguments: args}}}, &result)
		if err != nil {
			return nil, err
		}
		return result.Steps[0].Result, nil
	}
	apply := func(id string, args map[string]any) (changeStep, error) {
		var preview, committed approval.Plan
		err := call(ExecuteInput{Mode: "prepare", Steps: []Step{{ID: "change", Operation: id, Arguments: args}}}, &preview)
		if err != nil {
			return changeStep{}, err
		}
		signature, err := approval.Sign(preview, signingKey)
		if err != nil {
			return changeStep{}, err
		}
		if err := call(ExecuteInput{Mode: "apply", PlanID: preview.ID, Signature: signature}, &committed); err != nil {
			return changeStep{}, err
		}
		var report changeReport
		if err := json.Unmarshal(committed.Result, &report); err != nil {
			return changeStep{}, err
		}
		if len(report.Steps) != 1 || committed.State != approval.StateSucceeded {
			return changeStep{}, liveChangeError{state: committed.State, report: report}
		}
		return report.Steps[0], nil
	}
	for _, id := range []string{"core.ComputeClient.ListInstances", "core.VirtualNetworkClient.ListVcns", "objectstorage.ObjectStorageClient.ListBuckets"} {
		if _, err := read(id, map[string]any{"compartmentId": compartment, "limit": 1}); err != nil {
			t.Fatalf("%s: %v", id, err)
		}
	}
	if !write {
		return
	}
	nonce := make([]byte, 6)
	if _, err := rand.Read(nonce); err != nil {
		t.Fatal(err)
	}
	bucket := "oci-mcp-acceptance-" + hex.EncodeToString(nonce)
	t.Logf("dedicated test resource prefix: %s", bucket)
	waitFor := func(t *testing.T, op string, args map[string]any, key, id string, required func(map[string]any) bool) {
		t.Helper()
		deadline := time.Now().Add(30 * time.Second)
		for {
			result, err := read(op, args)
			if err != nil {
				t.Fatal(err)
			}
			var match map[string]any
			items, _ := result["items"].([]any)
			for _, item := range items {
				row, ok := item.(map[string]any)
				if ok && row[key] == id {
					match = row
					break
				}
			}
			if required(match) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s did not reach the expected state for %s", op, id)
			}
			time.Sleep(time.Second)
		}
	}
	present := func(row map[string]any) bool { return row != nil }
	gone := func(row map[string]any) bool { return row == nil || row["lifecycleState"] == "TERMINATED" }
	listArgs := map[string]any{"compartmentId": compartment, "limit": 200}
	t.Run("PrivateBucket", func(t *testing.T) {
		args := map[string]any{"compartmentId": compartment, "name": bucket}
		if _, err := apply("objectstorage.ObjectStorageClient.CreateBucket", args); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if _, err := apply("objectstorage.ObjectStorageClient.DeleteBucket", map[string]any{"compartmentId": compartment, "bucket": bucket}); err != nil {
				t.Errorf("cleanup %s: %v", bucket, err)
				return
			}
			waitFor(t, "objectstorage.ObjectStorageClient.ListBuckets", listArgs, "name", bucket, gone)
		}()
		waitFor(t, "objectstorage.ObjectStorageClient.ListBuckets", listArgs, "name", bucket, present)
		if _, err := apply("objectstorage.ObjectStorageClient.UpdateBucket", map[string]any{"compartmentId": compartment, "bucket": bucket, "tags": map[string]string{"validation": "oci-mcp"}}); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("PrivateNetwork", func(t *testing.T) {
		args := map[string]any{"compartmentId": compartment, "name": bucket, "cidr": "10.250.32.0/24"}
		changed, err := apply("core.VirtualNetworkClient.CreateVcn", args)
		if err != nil {
			t.Fatal(err)
		}
		vcnID, _ := changed.Result["id"].(string)
		if vcnID == "" {
			t.Fatalf("created VCN %s returned no ID", bucket)
		}
		defer func() {
			if _, err := apply("core.VirtualNetworkClient.DeleteVcn", map[string]any{"compartmentId": compartment, "resourceId": vcnID}); err != nil {
				t.Errorf("cleanup VCN %s: %v", vcnID, err)
				return
			}
			waitFor(t, "core.VirtualNetworkClient.ListVcns", listArgs, "id", vcnID, gone)
		}()
		waitFor(t, "core.VirtualNetworkClient.ListVcns", listArgs, "id", vcnID, func(row map[string]any) bool { return row["lifecycleState"] == "AVAILABLE" })
		args = map[string]any{"compartmentId": compartment, "vcnId": vcnID, "name": bucket + "-subnet", "cidr": "10.250.32.0/26"}
		changed, err = apply("core.VirtualNetworkClient.CreateSubnet", args)
		if err != nil {
			t.Fatal(err)
		}
		subnetID, _ := changed.Result["id"].(string)
		if subnetID == "" {
			t.Fatalf("created subnet in VCN %s returned no ID", vcnID)
		}
		defer func() {
			if _, err := apply("core.VirtualNetworkClient.DeleteSubnet", map[string]any{"compartmentId": compartment, "resourceId": subnetID}); err != nil {
				t.Errorf("cleanup subnet %s: %v", subnetID, err)
				return
			}
			waitFor(t, "core.VirtualNetworkClient.ListSubnets", map[string]any{"compartmentId": compartment, "vcnId": vcnID, "limit": 200}, "id", subnetID, gone)
		}()
		waitFor(t, "core.VirtualNetworkClient.ListSubnets", map[string]any{"compartmentId": compartment, "vcnId": vcnID, "limit": 200}, "id", subnetID, func(row map[string]any) bool { return row["lifecycleState"] == "AVAILABLE" })
		result, err := read("core.VirtualNetworkClient.GetSubnet", map[string]any{"compartmentId": compartment, "resourceId": subnetID})
		if err != nil {
			t.Fatal(err)
		}
		if result["prohibitPublicIpOnVnic"] != true {
			t.Fatal("subnet permits public IPs")
		}
	})
}

type liveMCPError struct{ content []mcp.Content }

func (e liveMCPError) Error() string {
	if len(e.content) != 0 {
		if segment, ok := e.content[0].(*mcp.TextContent); ok {
			return segment.Text
		}
	}
	return "live OCI MCP call failed"
}

type liveChangeError struct {
	state  string
	report changeReport
}

func (e liveChangeError) Error() string {
	if len(e.report.Steps) == 0 {
		return "unexpected live OCI plan state: " + e.state
	}
	step := e.report.Steps[len(e.report.Steps)-1]
	return e.state + " (request " + step.RequestID + "): " + step.Error
}
