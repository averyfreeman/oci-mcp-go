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
	readCatalog := NewRegistry(tenancy, region, []string{compartment})
	registerReadClients(readCatalog, ociClients{}, nil)
	operations := readCatalog.IDs()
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
	instances, err := read("core.ComputeClient.ListInstances", map[string]any{"compartmentId": compartment, "limit": 10})
	if err != nil {
		t.Fatalf("list test instances: %v", err)
	}
	instanceItems, _ := instances["items"].([]any)
	if len(instanceItems) == 0 {
		t.Log("instance detail chain skipped: dedicated compartment has no instances")
	} else if first, ok := instanceItems[0].(map[string]any); ok {
		instanceID, _ := first["id"].(string)
		if instanceID != "" {
			if _, err := read("core.ComputeClient.GetInstance", map[string]any{"compartmentId": compartment, "resourceId": instanceID}); err != nil {
				t.Logf("read surface gap core.ComputeClient.GetInstance: %v", err)
			}
			attachments, err := read("core.ComputeClient.ListVnicAttachments", map[string]any{"compartmentId": compartment, "instanceId": instanceID, "limit": 10})
			if err != nil {
				t.Logf("read surface gap core.ComputeClient.ListVnicAttachments: %v", err)
			} else if items, ok := attachments["items"].([]any); ok {
				for _, item := range items {
					attachment, ok := item.(map[string]any)
					if !ok {
						continue
					}
					vnicID, _ := attachment["vnicId"].(string)
					if vnicID == "" {
						continue
					}
					vnic, err := read("core.VirtualNetworkClient.GetVnic", map[string]any{"compartmentId": compartment, "resourceId": vnicID})
					if err != nil {
						t.Logf("read surface gap core.VirtualNetworkClient.GetVnic: %v", err)
						continue
					}
					if publicIP, _ := vnic["publicIp"].(string); publicIP != "" {
						t.Errorf("dedicated test instance VNIC has a public IP")
					}
					if subnetID, _ := vnic["subnetId"].(string); subnetID != "" {
						subnet, err := read("core.VirtualNetworkClient.GetSubnet", map[string]any{"compartmentId": compartment, "resourceId": subnetID})
						if err != nil {
							t.Logf("read surface gap core.VirtualNetworkClient.GetSubnet: %v", err)
						} else if privateOnly, _ := subnet["prohibitPublicIpOnVnic"].(bool); !privateOnly {
							t.Errorf("dedicated test subnet does not prohibit public IPs")
						}
					}
					break
				}
			}
		}
	}
	readCases := []struct {
		id   string
		args map[string]any
	}{
		{"identity.IdentityClient.ListRegionSubscriptions", map[string]any{}},
		{"identity.IdentityClient.ListAvailabilityDomains", map[string]any{"compartmentId": compartment}},
		{"identity.IdentityClient.ListCompartments", map[string]any{"compartmentId": compartment, "limit": 1}},
		{"core.ComputeClient.ListImages", map[string]any{"compartmentId": compartment, "limit": 1}},
		{"core.ComputeClient.ListShapes", map[string]any{"compartmentId": compartment, "limit": 1}},
		{"core.BlockstorageClient.ListVolumes", map[string]any{"compartmentId": compartment, "limit": 1}},
		{"containerengine.ContainerEngineClient.ListClusters", map[string]any{"compartmentId": compartment, "limit": 1}},
		{"database.DatabaseClient.ListAutonomousDatabases", map[string]any{"compartmentId": compartment, "limit": 1}},
		{"database.DatabaseClient.ListDbSystems", map[string]any{"compartmentId": compartment, "limit": 1}},
		{"functions.FunctionsManagementClient.ListApplications", map[string]any{"compartmentId": compartment, "limit": 1}},
		{"keymanagement.KmsVaultClient.ListVaults", map[string]any{"compartmentId": compartment, "limit": 1}},
		{"monitoring.MonitoringClient.ListAlarms", map[string]any{"compartmentId": compartment, "limit": 1}},
		{"monitoring.MonitoringClient.ListMetrics", map[string]any{"compartmentId": compartment, "namespace": "oci_computeagent", "limit": 1}},
		{"monitoring.MonitoringClient.SummarizeMetricsData", map[string]any{"compartmentId": compartment, "namespace": "oci_computeagent", "query": "CpuUtilization[1m].mean()", "start": time.Now().UTC().Add(-time.Hour).Format(time.RFC3339), "end": time.Now().UTC().Format(time.RFC3339)}},
		{"loadbalancer.LoadBalancerClient.ListLoadBalancers", map[string]any{"compartmentId": compartment, "limit": 1}},
		{"networkloadbalancer.NetworkLoadBalancerClient.ListNetworkLoadBalancers", map[string]any{"compartmentId": compartment, "limit": 1}},
		{"objectstorage.ObjectStorageClient.GetNamespace", map[string]any{}},
		{"resourcesearch.ResourceSearchClient.ListResourceTypes", map[string]any{"limit": 1}},
		{"resourcesearch.ResourceSearchClient.SearchResources", map[string]any{"compartmentId": compartment, "limit": 1}},
	}
	for _, tc := range readCases {
		result, err := read(tc.id, tc.args)
		if err != nil {
			t.Logf("read surface gap %s: %v", tc.id, err)
			continue
		}
		t.Logf("read surface passed %s (result fields: %d)", tc.id, len(result))
	}
	if buckets, err := read("objectstorage.ObjectStorageClient.ListBuckets", map[string]any{"compartmentId": compartment, "limit": 20}); err != nil {
		t.Logf("read surface gap objectstorage.ObjectStorageClient.ListBuckets: %v", err)
	} else if items, ok := buckets["items"].([]any); ok {
		found := false
		for _, item := range items {
			bucket, ok := item.(map[string]any)
			if !ok {
				continue
			}
			name, _ := bucket["name"].(string)
			if name == "" {
				continue
			}
			found = true
			if _, err := read("objectstorage.ObjectStorageClient.ListObjects", map[string]any{"compartmentId": compartment, "bucket": name, "limit": 1}); err != nil {
				t.Logf("read surface gap objectstorage.ObjectStorageClient.ListObjects: %v", err)
			} else {
				t.Log("read surface passed objectstorage.ObjectStorageClient.ListObjects")
			}
			break
		}
		if !found {
			t.Log("ListObjects skipped: no accessible bucket is present in the test compartment")
		}
	}
	if clusters, err := read("containerengine.ContainerEngineClient.ListClusters", map[string]any{"compartmentId": compartment, "limit": 20}); err == nil {
		if items, ok := clusters["items"].([]any); ok {
			found := false
			for _, item := range items {
				cluster, ok := item.(map[string]any)
				if !ok {
					continue
				}
				clusterID, _ := cluster["id"].(string)
				if clusterID == "" {
					continue
				}
				found = true
				if _, err := read("containerengine.ContainerEngineClient.ListNodePools", map[string]any{"compartmentId": compartment, "clusterId": clusterID, "limit": 1}); err != nil {
					t.Logf("read surface gap containerengine.ContainerEngineClient.ListNodePools: %v", err)
				} else {
					t.Log("read surface passed containerengine.ContainerEngineClient.ListNodePools")
				}
				break
			}
			if !found {
				t.Log("ListNodePools skipped: no accessible OKE cluster is present in the test compartment")
			}
		}
	} else {
		t.Logf("read surface gap containerengine.ContainerEngineClient.ListClusters: %v", err)
	}
	if applications, err := read("functions.FunctionsManagementClient.ListApplications", map[string]any{"compartmentId": compartment, "limit": 20}); err == nil {
		if items, ok := applications["items"].([]any); ok {
			found := false
			for _, item := range items {
				application, ok := item.(map[string]any)
				if !ok {
					continue
				}
				applicationID, _ := application["id"].(string)
				if applicationID == "" {
					continue
				}
				found = true
				if _, err := read("functions.FunctionsManagementClient.ListFunctions", map[string]any{"compartmentId": compartment, "resourceId": applicationID, "limit": 1}); err != nil {
					t.Logf("read surface gap functions.FunctionsManagementClient.ListFunctions: %v", err)
				} else {
					t.Log("read surface passed functions.FunctionsManagementClient.ListFunctions")
				}
				break
			}
			if !found {
				t.Log("ListFunctions skipped: no accessible Functions application is present in the test compartment")
			}
		}
	} else {
		t.Logf("read surface gap functions.FunctionsManagementClient.ListApplications: %v", err)
	}
	if vaults, err := read("keymanagement.KmsVaultClient.ListVaults", map[string]any{"compartmentId": compartment, "limit": 20}); err == nil {
		if items, ok := vaults["items"].([]any); ok {
			found := false
			for _, item := range items {
				vault, ok := item.(map[string]any)
				if !ok {
					continue
				}
				vaultID, _ := vault["id"].(string)
				if vaultID == "" {
					continue
				}
				found = true
				if _, err := read("keymanagement.KmsVaultClient.GetVault", map[string]any{"compartmentId": compartment, "resourceId": vaultID}); err != nil {
					t.Logf("read surface gap keymanagement.KmsVaultClient.GetVault: %v", err)
					break
				}
				if _, err := read("keymanagement.KmsManagementClient.ListKeys", map[string]any{"compartmentId": compartment, "resourceId": vaultID, "limit": 1}); err != nil {
					t.Logf("read surface gap keymanagement.KmsManagementClient.ListKeys: %v", err)
				} else {
					t.Log("read surface passed keymanagement.KmsManagementClient.ListKeys")
				}
				break
			}
			if !found {
				t.Log("ListKeys skipped: no accessible KMS vault is present in the test compartment")
			}
		}
	} else {
		t.Logf("read surface gap keymanagement.KmsVaultClient.ListVaults: %v", err)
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
