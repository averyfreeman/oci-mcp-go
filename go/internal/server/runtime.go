package server

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/oracle/oci-go-sdk/v65/common"
	"github.com/oracle/oci-go-sdk/v65/containerengine"
	"github.com/oracle/oci-go-sdk/v65/core"
	"github.com/oracle/oci-go-sdk/v65/database"
	"github.com/oracle/oci-go-sdk/v65/functions"
	"github.com/oracle/oci-go-sdk/v65/identity"
	"github.com/oracle/oci-go-sdk/v65/keymanagement"
	"github.com/oracle/oci-go-sdk/v65/loadbalancer"
	"github.com/oracle/oci-go-sdk/v65/monitoring"
	"github.com/oracle/oci-go-sdk/v65/networkloadbalancer"
	"github.com/oracle/oci-go-sdk/v65/objectstorage"
	"github.com/oracle/oci-go-sdk/v65/resourcesearch"
	"github.com/oracle/oci-go-sdk/v65/workrequests"

	"github.com/sarthak-pansare/oci-mcp-server/go/internal/approval"
)

type Config struct {
	OCIConfigFile     string   `json:"ociConfigFile,omitempty"`
	ReadProfile       string   `json:"readProfile,omitempty"`
	Tenancy           string   `json:"tenancy"`
	Region            string   `json:"region"`
	Compartments      []string `json:"compartments"`
	Operations        []string `json:"operations"`
	WriteProfile      string   `json:"writeProfile,omitempty"`
	ApprovalPublicKey string   `json:"approvalPublicKey,omitempty"`
	Journal           string   `json:"journal,omitempty"`
	InstanceID        string   `json:"instanceId,omitempty"`
	DisableWrites     bool     `json:"disableWrites,omitempty"`
}

type quietSDKLogger struct{}

func (quietSDKLogger) LogLevel() int                 { return 0 }
func (quietSDKLogger) Log(int, string, ...any) error { return nil }

func Open(configPath string) (*mcp.Server, func() error, error) {
	common.SetSDKLogger(quietSDKLogger{})
	cfg, err := readConfig(policyPath(configPath, os.UserConfigDir))
	if err != nil {
		return nil, nil, err
	}
	r := NewRegistry(cfg.Tenancy, cfg.Region, cfg.Compartments)
	ociPath := os.Getenv("OCI_CONFIG_FILE")
	if ociPath == "" {
		ociPath = cfg.OCIConfigFile
	}
	if ociPath == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, nil, errors.New("set OCI_CONFIG_FILE to an OCI profile file")
		}
		ociPath = filepath.Join(home, ".oci", "config")
	}
	profile := os.Getenv("OCI_PROFILE")
	if profile == "" {
		profile = cfg.ReadProfile
	}
	if profile == "" {
		profile = "DEFAULT"
	}
	readProvider, err := providerFor(ociPath, profile, cfg)
	if err != nil {
		return nil, nil, err
	}
	readClients, err := newOCIClients(readProvider)
	if err != nil {
		return nil, nil, err
	}
	registerReadClients(r, readClients, readProvider)
	var engine ChangeHandler
	closeStore := func() error { return nil }
	if cfg.WriteProfile != "" {
		writeClients := ociClients{}
		writePrincipal := ""
		if !cfg.DisableWrites {
			provider, err := providerFor(ociPath, cfg.WriteProfile, cfg)
			if err != nil {
				return nil, nil, err
			}
			readUser, _ := readProvider.UserOCID()
			writeUser, _ := provider.UserOCID()
			writePrincipal = writeUser
			if readUser == "" || writeUser == "" || readUser == writeUser {
				return nil, nil, errors.New("read and write OCI profiles must use different principals")
			}
			writeClients, err = newOCIWriteClients(provider)
			if err != nil {
				return nil, nil, err
			}
		}
		registerWriteClients(r, writeClients)
		key, err := base64.StdEncoding.DecodeString(cfg.ApprovalPublicKey)
		if err != nil || len(key) != ed25519.PublicKeySize {
			return nil, nil, errors.New("approvalPublicKey must encode a 32-byte Ed25519 public key")
		}
		store, err := approval.Open(cfg.Journal)
		if err != nil {
			return nil, nil, err
		}
		closeStore = store.Close
		engine = &ChangeEngine{registry: r, store: store, publicKey: ed25519.PublicKey(key), instanceID: cfg.InstanceID, policyVersion: serverVersion + "/" + cfg.WriteProfile + "/" + writePrincipal, enabled: !cfg.DisableWrites,
			reconcile: func(ctx context.Context, compartment, workID string) (string, error) {
				res, err := readClients.work.GetWorkRequest(ctx, workrequests.GetWorkRequestRequest{WorkRequestId: &workID, RequestMetadata: requestMetadata()})
				if err != nil {
					return "", serviceError(err)
				}
				if err := r.scoped(compartment, res.CompartmentId); err != nil {
					return "", err
				}
				return string(res.Status), nil
			}}
	}
	if err := r.Select(cfg.Operations); err != nil {
		_ = closeStore()
		return nil, nil, err
	}
	r.hideWrites = cfg.DisableWrites
	mcpServer, err := NewMCP(r, engine)
	if err != nil {
		_ = closeStore()
		return nil, nil, err
	}
	return mcpServer, closeStore, nil
}

func policyPath(explicit string, configDir func() (string, error)) string {
	if explicit != "" {
		return explicit
	}
	root, err := configDir()
	if err != nil || root == "" {
		return ""
	}
	return filepath.Join(root, "oci-mcp-go", "config.json")
}

func readConfig(path string) (Config, error) {
	var cfg Config
	if path == "" {
		return cfg, errors.New("set OCI_MCP_CONFIG to the server policy JSON path")
	}
	f, err := os.Open(path)
	if err != nil {
		return cfg, fmt.Errorf("could not read OCI server policy (set OCI_MCP_CONFIG or use the default config directory): %w", err)
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, (64<<10)+1))
	if err != nil || len(raw) > 64<<10 {
		return cfg, errors.New("cannot read server policy or it exceeds 64 KiB")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		return cfg, fmt.Errorf("invalid server policy: %w", err)
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return cfg, errors.New("server policy must contain exactly one JSON object")
	}
	if cfg.Tenancy == "" || cfg.Region == "" || len(cfg.Compartments) == 0 || len(cfg.Operations) == 0 {
		return cfg, errors.New("policy requires tenancy, region, compartments and explicit operations")
	}
	for _, compartment := range cfg.Compartments {
		if strings.TrimSpace(compartment) == "" {
			return cfg, errors.New("empty compartment in policy")
		}
	}
	if cfg.WriteProfile != "" {
		if cfg.ApprovalPublicKey == "" || cfg.Journal == "" || cfg.InstanceID == "" {
			return cfg, errors.New("writeProfile requires approvalPublicKey, journal and instanceId")
		}
		if !filepath.IsAbs(cfg.Journal) {
			return cfg, errors.New("journal must be an absolute path")
		}
	} else if cfg.ApprovalPublicKey != "" || cfg.Journal != "" || cfg.InstanceID != "" || cfg.DisableWrites {
		return cfg, errors.New("write settings require writeProfile")
	}
	return cfg, nil
}

type regionalProvider struct {
	common.ConfigurationProvider
	region string
}

func (p regionalProvider) Region() (string, error) { return p.region, nil }

func providerFor(path, profile string, cfg Config) (common.ConfigurationProvider, error) {
	p, err := common.ConfigurationProviderFromFileWithProfile(path, profile, "")
	if err != nil {
		return nil, errors.New("cannot load the requested OCI configuration profile")
	}
	tenancy, err := p.TenancyOCID()
	if err != nil || tenancy != cfg.Tenancy {
		return nil, errors.New("OCI profile tenancy does not match server policy")
	}
	region := os.Getenv("OCI_REGION")
	if region == "" {
		region, err = p.Region()
		if err != nil {
			return nil, errors.New("OCI profile region is unavailable")
		}
	}
	if !strings.EqualFold(region, cfg.Region) {
		return nil, errors.New("OCI region does not match server policy")
	}
	return regionalProvider{p, strings.ToLower(cfg.Region)}, nil
}

type ociClients struct {
	compute    core.ComputeClient
	network    core.VirtualNetworkClient
	block      core.BlockstorageClient
	lb         loadbalancer.LoadBalancerClient
	nlb        networkloadbalancer.NetworkLoadBalancerClient
	oke        containerengine.ContainerEngineClient
	functions  functions.FunctionsManagementClient
	database   database.DatabaseClient
	vault      keymanagement.KmsVaultClient
	monitoring monitoring.MonitoringClient
	identity   identity.IdentityClient
	object     objectstorage.ObjectStorageClient
	search     resourcesearch.ResourceSearchClient
	work       workrequests.WorkRequestClient
}

func newClient[T any](p common.ConfigurationProvider, result *T, build func(common.ConfigurationProvider) (T, error)) func() error {
	return func() error {
		client, err := build(p)
		if err != nil {
			return errors.New("cannot initialize OCI service client from the configured profile")
		}
		*result = client
		return nil
	}
}

func newOCIWriteClients(p common.ConfigurationProvider) (ociClients, error) {
	var c ociClients
	for _, init := range []func() error{
		newClient(p, &c.compute, core.NewComputeClientWithConfigurationProvider),
		newClient(p, &c.network, core.NewVirtualNetworkClientWithConfigurationProvider),
		newClient(p, &c.object, objectstorage.NewObjectStorageClientWithConfigurationProvider),
	} {
		if err := init(); err != nil {
			return c, err
		}
	}
	return c, nil
}

func newOCIClients(p common.ConfigurationProvider) (ociClients, error) {
	c, err := newOCIWriteClients(p)
	if err != nil {
		return c, err
	}
	for _, init := range []func() error{
		newClient(p, &c.block, core.NewBlockstorageClientWithConfigurationProvider),
		newClient(p, &c.lb, loadbalancer.NewLoadBalancerClientWithConfigurationProvider),
		newClient(p, &c.nlb, networkloadbalancer.NewNetworkLoadBalancerClientWithConfigurationProvider),
		newClient(p, &c.oke, containerengine.NewContainerEngineClientWithConfigurationProvider),
		newClient(p, &c.functions, functions.NewFunctionsManagementClientWithConfigurationProvider),
		newClient(p, &c.database, database.NewDatabaseClientWithConfigurationProvider),
		newClient(p, &c.vault, keymanagement.NewKmsVaultClientWithConfigurationProvider),
		newClient(p, &c.monitoring, monitoring.NewMonitoringClientWithConfigurationProvider),
		newClient(p, &c.identity, identity.NewIdentityClientWithConfigurationProvider),
		newClient(p, &c.search, resourcesearch.NewResourceSearchClientWithConfigurationProvider),
		newClient(p, &c.work, workrequests.NewWorkRequestClientWithConfigurationProvider),
	} {
		if err := init(); err != nil {
			return c, err
		}
	}
	return c, nil
}

func registerReadClients(r *Registry, c ociClients, provider common.ConfigurationProvider) {
	RegisterCompute(r, &c.compute)
	registerComputeReads(r, &c.compute)
	registerNetworkReads(r, &c.network)
	registerBlockReads(r, &c.block)
	registerLBReads(r, &c.lb)
	registerNLBReads(r, &c.nlb)
	registerOKEReads(r, &c.oke)
	registerFunctionReads(r, &c.functions)
	registerDatabaseReads(r, &c.database)
	registerVaultReads(r, &c.vault)
	registerAlarmReads(r, &c.monitoring)
	registerDetailReads(r, &c.compute, &c.network, &c.vault)
	registerIdentityReads(r, &c.identity)
	registerSearchReads(r, &c.search)
	registerObjectReads(r, &c.object)
	registerChildrenReads(r, &c.functions, &c.vault, provider)
	registerMonitoringReads(r, &c.monitoring)
	registerWorkRequests(r, &c.work, &c.oke, &c.object)
	registerNSGRead(r, &c.network)
}

func registerWriteClients(r *Registry, c ociClients) {
	registerComputeWrites(r, &c.compute, &c.network)
	registerNetworkWrites(r, &c.network)
	registerBucketWrites(r, &c.object)
}

func CatalogIDs() []string {
	r := NewRegistry("", "", nil)
	registerReadClients(r, ociClients{}, nil)
	registerWriteClients(r, ociClients{})
	return r.IDs()
}
