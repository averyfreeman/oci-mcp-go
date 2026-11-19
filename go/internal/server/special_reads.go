package server

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/oracle/oci-go-sdk/v65/common"
	"github.com/oracle/oci-go-sdk/v65/containerengine"
	"github.com/oracle/oci-go-sdk/v65/core"
	"github.com/oracle/oci-go-sdk/v65/functions"
	"github.com/oracle/oci-go-sdk/v65/identity"
	"github.com/oracle/oci-go-sdk/v65/keymanagement"
	"github.com/oracle/oci-go-sdk/v65/monitoring"
	"github.com/oracle/oci-go-sdk/v65/objectstorage"
	"github.com/oracle/oci-go-sdk/v65/resourcesearch"
	"github.com/oracle/oci-go-sdk/v65/workrequests"
)

func value(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func (r *Registry) scoped(expected string, actual *string) error {
	if r.CheckCompartment(expected) != nil || expected != value(actual) {
		return errors.New("resource is outside the requested compartment")
	}
	return nil
}

type scopedArgs struct {
	CompartmentID string `json:"compartmentId"`
}
type scopedID struct {
	scopedArgs
	ResourceID string `json:"resourceId"`
}

func registerScopedGet[T any](r *Registry, id, area, summary string, fields []string, get func(context.Context, *string) (T, *string, error)) {
	add(r, operation{ID: id, Area: area, Class: "read", Summary: summary, Fields: fields}, func(ctx context.Context, in scopedID) (map[string]any, error) {
		if err := r.CheckCompartment(in.CompartmentID); err != nil {
			return nil, err
		}
		obj, compartment, err := get(ctx, &in.ResourceID)
		if err != nil {
			return nil, serviceError(err)
		}
		if err := r.scoped(in.CompartmentID, compartment); err != nil {
			return nil, err
		}
		return project(obj, fields...)
	})
}

func registerDetailReads(r *Registry, compute *core.ComputeClient, net *core.VirtualNetworkClient, vault *keymanagement.KmsVaultClient) {
	registerScopedGet(r, "core.ComputeClient.GetInstance", "compute", "Inspect an instance", []string{"id", "displayName", "lifecycleState", "shape", "availabilityDomain", "compartmentId"}, func(ctx context.Context, id *string) (core.Instance, *string, error) {
		res, err := compute.GetInstance(ctx, core.GetInstanceRequest{InstanceId: id})
		return res.Instance, res.CompartmentId, err
	})
	registerScopedGet(r, "core.VirtualNetworkClient.GetSubnet", "networking", "Inspect a subnet", []string{"id", "displayName", "lifecycleState", "vcnId", "cidrBlock", "routeTableId", "prohibitPublicIpOnVnic", "prohibitInternetIngress"}, func(ctx context.Context, id *string) (core.Subnet, *string, error) {
		res, err := net.GetSubnet(ctx, core.GetSubnetRequest{SubnetId: id})
		return res.Subnet, res.CompartmentId, err
	})
	registerScopedGet(r, "core.VirtualNetworkClient.GetVnic", "networking", "Inspect a VNIC", []string{"id", "displayName", "privateIp", "publicIp", "subnetId", "lifecycleState"}, func(ctx context.Context, id *string) (core.Vnic, *string, error) {
		res, err := net.GetVnic(ctx, core.GetVnicRequest{VnicId: id})
		return res.Vnic, res.CompartmentId, err
	})
	registerScopedGet(r, "keymanagement.KmsVaultClient.GetVault", "security", "Inspect vault metadata", []string{"id", "displayName", "lifecycleState", "vaultType"}, func(ctx context.Context, id *string) (keymanagement.Vault, *string, error) {
		res, err := vault.GetVault(ctx, keymanagement.GetVaultRequest{VaultId: id})
		return res.Vault, res.CompartmentId, err
	})
}

func registerIdentityReads(r *Registry, client *identity.IdentityClient) {
	add(r, operation{ID: "oci.Scope.Current", Area: "identity", Class: "read", Summary: "Show the active OCI tenancy, region and permitted compartments", Fields: []string{"tenancy", "region", "compartments"}}, func(_ context.Context, _ struct{}) (map[string]any, error) {
		return project(map[string]any{"tenancy": r.tenancy, "region": r.region, "compartments": orderedCompartments(r)}, "tenancy", "region", "compartments")
	})
	registerList(r, "identity.IdentityClient.ListCompartments", "identity", "List permitted direct child compartments", basicList, func(ctx context.Context, in listArgs, limit *int) (map[string]any, error) {
		res, err := client.ListCompartments(ctx, identity.ListCompartmentsRequest{CompartmentId: &in.CompartmentID, Limit: limit, Page: optional(in.Page), AccessLevel: identity.ListCompartmentsAccessLevelAccessible})
		if err != nil {
			return nil, serviceError(err)
		}
		items := make([]identity.Compartment, 0, len(res.Items))
		for _, c := range res.Items {
			if r.compartments[value(c.Id)] {
				items = append(items, c)
			}
		}
		return listPage(items, res.OpcNextPage, res.OpcRequestId, "id", "name", "lifecycleState", "compartmentId")
	})
	add(r, operation{ID: "identity.IdentityClient.ListRegionSubscriptions", Area: "identity", Class: "read", Summary: "List subscribed regions for the active tenancy", Fields: []string{"items", "requestId"}}, func(ctx context.Context, _ struct{}) (map[string]any, error) {
		res, err := client.ListRegionSubscriptions(ctx, identity.ListRegionSubscriptionsRequest{TenancyId: &r.tenancy})
		if err != nil {
			return nil, serviceError(err)
		}
		return listPage(res.Items, nil, res.OpcRequestId, "regionName", "regionKey", "status", "isHomeRegion")
	})
	add(r, operation{ID: "identity.IdentityClient.ListAvailabilityDomains", Area: "identity", Class: "read", Summary: "List availability domains", Fields: []string{"items", "requestId"}}, func(ctx context.Context, in scopedArgs) (map[string]any, error) {
		if err := r.CheckCompartment(in.CompartmentID); err != nil {
			return nil, err
		}
		res, err := client.ListAvailabilityDomains(ctx, identity.ListAvailabilityDomainsRequest{CompartmentId: &in.CompartmentID})
		if err != nil {
			return nil, serviceError(err)
		}
		return listPage(res.Items, nil, res.OpcRequestId, "id", "name")
	})
}

type resourceSearchArgs struct {
	listArgs
	ResourceType string `json:"resourceType,omitempty"`
}
type unscopedPage struct {
	Limit int    `json:"limit,omitempty"`
	Page  string `json:"page,omitempty"`
}

var searchIdentifier = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]{0,100}$`)

func registerSearchReads(r *Registry, client *resourcesearch.ResourceSearchClient) {
	add(r, operation{ID: "resourcesearch.ResourceSearchClient.SearchResources", Area: "identity", Class: "read", Summary: "Search OCI resource inventory in one permitted compartment", Fields: []string{"items", "nextPage", "requestId"}}, func(ctx context.Context, in resourceSearchArgs) (map[string]any, error) {
		if err := r.CheckCompartment(in.CompartmentID); err != nil {
			return nil, err
		}
		limit, err := pageLimit(in.Limit)
		if err != nil {
			return nil, err
		}
		if !searchIdentifier.MatchString(in.CompartmentID) || (in.ResourceType != "" && !searchIdentifier.MatchString(in.ResourceType)) {
			return nil, errors.New("invalid search compartment or resource type")
		}
		resourceType := in.ResourceType
		if resourceType == "" {
			resourceType = "all"
		}
		query := "query " + resourceType + " resources where compartmentId = '" + in.CompartmentID + "'"
		res, err := client.SearchResources(ctx, resourcesearch.SearchResourcesRequest{SearchDetails: resourcesearch.StructuredSearchDetails{Query: &query}, TenantId: &r.tenancy, Limit: limit, Page: optional(in.Page)})
		if err != nil {
			return nil, serviceError(err)
		}
		items := make([]resourcesearch.ResourceSummary, 0, len(res.Items))
		for _, item := range res.Items {
			if value(item.CompartmentId) == in.CompartmentID {
				items = append(items, item)
			}
		}
		return listPage(items, res.OpcNextPage, res.OpcRequestId, "identifier", "displayName", "resourceType", "lifecycleState", "compartmentId")
	})
	add(r, operation{ID: "resourcesearch.ResourceSearchClient.ListResourceTypes", Area: "identity", Class: "read", Summary: "List resource types indexed by OCI Search", Fields: []string{"items", "nextPage", "requestId"}}, func(ctx context.Context, in unscopedPage) (map[string]any, error) {
		limit, err := pageLimit(in.Limit)
		if err != nil {
			return nil, err
		}
		res, err := client.ListResourceTypes(ctx, resourcesearch.ListResourceTypesRequest{Limit: limit, Page: optional(in.Page)})
		if err != nil {
			return nil, serviceError(err)
		}
		return listPage(res.Items, res.OpcNextPage, res.OpcRequestId, "name")
	})
}

func getNamespace(ctx context.Context, client *objectstorage.ObjectStorageClient) (string, error) {
	res, err := client.GetNamespace(ctx, objectstorage.GetNamespaceRequest{})
	if err != nil {
		return "", serviceError(err)
	}
	if value(res.Value) == "" {
		return "", errors.New("OCI returned no Object Storage namespace")
	}
	return *res.Value, nil
}

func (r *Registry) scopedBucket(ctx context.Context, client *objectstorage.ObjectStorageClient, compartment, name string) (string, objectstorage.GetBucketResponse, error) {
	if err := r.CheckCompartment(compartment); err != nil {
		return "", objectstorage.GetBucketResponse{}, err
	}
	namespace, err := getNamespace(ctx, client)
	if err != nil {
		return "", objectstorage.GetBucketResponse{}, err
	}
	res, err := client.GetBucket(ctx, objectstorage.GetBucketRequest{NamespaceName: &namespace, BucketName: &name})
	if err != nil {
		return "", res, serviceError(err)
	}
	if err := r.scoped(compartment, res.CompartmentId); err != nil {
		return "", res, err
	}
	return namespace, res, nil
}

type listObjectsArgs struct {
	listArgs
	Bucket string `json:"bucket"`
	Prefix string `json:"prefix,omitempty"`
}

func registerObjectReads(r *Registry, client *objectstorage.ObjectStorageClient) {
	add(r, operation{ID: "objectstorage.ObjectStorageClient.GetNamespace", Area: "storage", Class: "read", Summary: "Get the active tenancy's Object Storage namespace", Fields: []string{"namespace"}}, func(ctx context.Context, _ struct{}) (map[string]any, error) {
		name, err := getNamespace(ctx, client)
		if err != nil {
			return nil, err
		}
		return map[string]any{"namespace": name}, nil
	})
	registerList(r, "objectstorage.ObjectStorageClient.ListBuckets", "storage", "List Object Storage buckets", basicList, func(ctx context.Context, in listArgs, limit *int) (map[string]any, error) {
		ns, err := getNamespace(ctx, client)
		if err != nil {
			return nil, err
		}
		res, err := client.ListBuckets(ctx, objectstorage.ListBucketsRequest{NamespaceName: &ns, CompartmentId: &in.CompartmentID, Limit: limit, Page: optional(in.Page)})
		if err != nil {
			return nil, serviceError(err)
		}
		return listPage(res.Items, res.OpcNextPage, res.OpcRequestId, "name", "compartmentId", "timeCreated")
	})
	registerList(r, "objectstorage.ObjectStorageClient.ListObjects", "storage", "List object metadata in a verified bucket", func(in listObjectsArgs) listArgs { return in.listArgs }, func(ctx context.Context, in listObjectsArgs, limit *int) (map[string]any, error) {
		ns, _, err := r.scopedBucket(ctx, client, in.CompartmentID, in.Bucket)
		if err != nil {
			return nil, err
		}
		fields := "name,size,timeCreated,storageTier"
		res, err := client.ListObjects(ctx, objectstorage.ListObjectsRequest{NamespaceName: &ns, BucketName: &in.Bucket, Limit: limit, Start: optional(in.Page), Prefix: optional(in.Prefix), Fields: &fields})
		if err != nil {
			return nil, serviceError(err)
		}
		return listPage(res.Objects, res.NextStartWith, res.OpcRequestId, "name", "size", "timeCreated", "storageTier")
	})
}

type listChildrenArgs struct {
	listArgs
	ResourceID string `json:"resourceId"`
}

func registerChildrenReads(r *Registry, fn *functions.FunctionsManagementClient, vault *keymanagement.KmsVaultClient, provider common.ConfigurationProvider) {
	registerList(r, "functions.FunctionsManagementClient.ListFunctions", "delivery", "List functions in a verified application", func(in listChildrenArgs) listArgs { return in.listArgs }, func(ctx context.Context, in listChildrenArgs, limit *int) (map[string]any, error) {
		parent, err := fn.GetApplication(ctx, functions.GetApplicationRequest{ApplicationId: &in.ResourceID})
		if err != nil {
			return nil, serviceError(err)
		}
		if err := r.scoped(in.CompartmentID, parent.CompartmentId); err != nil {
			return nil, err
		}
		res, err := fn.ListFunctions(ctx, functions.ListFunctionsRequest{ApplicationId: &in.ResourceID, Limit: limit, Page: optional(in.Page)})
		if err != nil {
			return nil, serviceError(err)
		}
		return listPage(res.Items, res.OpcNextPage, res.OpcRequestId, "id", "displayName", "lifecycleState", "applicationId", "memoryInMBs", "timeoutInSeconds")
	})
	registerList(r, "keymanagement.KmsManagementClient.ListKeys", "security", "List key metadata in a verified vault", func(in listChildrenArgs) listArgs { return in.listArgs }, func(ctx context.Context, in listChildrenArgs, limit *int) (map[string]any, error) {
		parent, err := vault.GetVault(ctx, keymanagement.GetVaultRequest{VaultId: &in.ResourceID})
		if err != nil {
			return nil, serviceError(err)
		}
		if err := r.scoped(in.CompartmentID, parent.CompartmentId); err != nil {
			return nil, err
		}
		endpoint := value(parent.ManagementEndpoint)
		if !validVaultEndpoint(endpoint, r.region) {
			return nil, errors.New("OCI returned an invalid vault management endpoint")
		}
		client, err := keymanagement.NewKmsManagementClientWithConfigurationProvider(provider, endpoint)
		if err != nil {
			return nil, serviceError(err)
		}
		if base, ok := client.HTTPClient.(*http.Client); ok {
			clone := *base
			clone.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
			client.HTTPClient = &clone
		}
		res, err := client.ListKeys(ctx, keymanagement.ListKeysRequest{CompartmentId: &in.CompartmentID, Limit: limit, Page: optional(in.Page)})
		if err != nil {
			return nil, serviceError(err)
		}
		return listPage(res.Items, res.OpcNextPage, res.OpcRequestId, "id", "displayName", "lifecycleState", "keyShape", "protectionMode")
	})
}

type listMetricsArgs struct {
	listArgs
	Namespace string `json:"namespace"`
	Name      string `json:"name,omitempty"`
}
type metricsArgs struct {
	scopedArgs
	Namespace string `json:"namespace"`
	Query     string `json:"query"`
	Start     string `json:"start"`
	End       string `json:"end"`
}

func registerMonitoringReads(r *Registry, client *monitoring.MonitoringClient) {
	registerList(r, "monitoring.MonitoringClient.ListMetrics", "observability", "List metric definitions by namespace", func(in listMetricsArgs) listArgs { return in.listArgs }, func(ctx context.Context, in listMetricsArgs, limit *int) (map[string]any, error) {
		res, err := client.ListMetrics(ctx, monitoring.ListMetricsRequest{CompartmentId: &in.CompartmentID, Limit: limit, Page: optional(in.Page), ListMetricsDetails: monitoring.ListMetricsDetails{Namespace: &in.Namespace, Name: optional(in.Name)}})
		if err != nil {
			return nil, serviceError(err)
		}
		return listPage(res.Items, res.OpcNextPage, res.OpcRequestId, "name", "namespace", "resourceGroup", "dimensions")
	})
	add(r, operation{ID: "monitoring.MonitoringClient.SummarizeMetricsData", Area: "observability", Class: "read", Summary: "Run a bounded OCI Monitoring MQL query", Fields: []string{"items", "requestId"}}, func(ctx context.Context, in metricsArgs) (map[string]any, error) {
		if err := r.CheckCompartment(in.CompartmentID); err != nil {
			return nil, err
		}
		start, e1 := time.Parse(time.RFC3339, in.Start)
		end, e2 := time.Parse(time.RFC3339, in.End)
		if e1 != nil || e2 != nil || !start.Before(end) || end.Sub(start) > 24*time.Hour || len(in.Query) > 2048 {
			return nil, errors.New("provide a valid MQL query and RFC3339 time range of up to 24 hours")
		}
		res, err := client.SummarizeMetricsData(ctx, monitoring.SummarizeMetricsDataRequest{CompartmentId: &in.CompartmentID, SummarizeMetricsDataDetails: monitoring.SummarizeMetricsDataDetails{Namespace: &in.Namespace, Query: &in.Query, StartTime: &common.SDKTime{Time: start}, EndTime: &common.SDKTime{Time: end}}})
		if err != nil {
			return nil, serviceError(err)
		}
		return listPage(res.Items, nil, res.OpcRequestId, "name", "namespace", "resourceGroup", "dimensions", "aggregatedDatapoints")
	})
}

func registerWorkRequests(r *Registry, client *workrequests.WorkRequestClient, oke *containerengine.ContainerEngineClient, obj *objectstorage.ObjectStorageClient) {
	fields := []string{"id", "status", "operationType", "percentComplete", "timeAccepted", "timeFinished"}
	registerScopedGet(r, "workrequests.WorkRequestClient.GetWorkRequest", "observability", "Inspect a scoped OCI work request", fields, func(ctx context.Context, id *string) (workrequests.WorkRequest, *string, error) {
		res, err := client.GetWorkRequest(ctx, workrequests.GetWorkRequestRequest{WorkRequestId: id})
		return res.WorkRequest, res.CompartmentId, err
	})
	registerScopedGet(r, "containerengine.ContainerEngineClient.GetWorkRequest", "containers", "Inspect a scoped OKE work request", fields, func(ctx context.Context, id *string) (containerengine.WorkRequest, *string, error) {
		res, err := oke.GetWorkRequest(ctx, containerengine.GetWorkRequestRequest{WorkRequestId: id})
		return res.WorkRequest, res.CompartmentId, err
	})
	registerScopedGet(r, "objectstorage.ObjectStorageClient.GetWorkRequest", "storage", "Inspect a scoped Object Storage work request", fields, func(ctx context.Context, id *string) (objectstorage.WorkRequest, *string, error) {
		res, err := obj.GetWorkRequest(ctx, objectstorage.GetWorkRequestRequest{WorkRequestId: id})
		return res.WorkRequest, res.CompartmentId, err
	})
}

func validVaultEndpoint(endpoint, region string) bool {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return false
	}
	sdkRegion := common.StringToRegion(region)
	suffix := "-management.kms." + string(sdkRegion) + "." + sdkRegion.SecondLevelDomain()
	prefix, ok := strings.CutSuffix(strings.ToLower(u.Hostname()), suffix)
	return ok && searchIdentifier.MatchString(prefix) && !strings.ContainsAny(prefix, "._")
}
