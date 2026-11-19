package server

import (
	"context"
	"encoding/json"

	"github.com/oracle/oci-go-sdk/v65/containerengine"
	"github.com/oracle/oci-go-sdk/v65/core"
	"github.com/oracle/oci-go-sdk/v65/database"
	"github.com/oracle/oci-go-sdk/v65/functions"
	"github.com/oracle/oci-go-sdk/v65/keymanagement"
	"github.com/oracle/oci-go-sdk/v65/loadbalancer"
	"github.com/oracle/oci-go-sdk/v65/monitoring"
	"github.com/oracle/oci-go-sdk/v65/networkloadbalancer"
)

func listPage[T any](items []T, next, requestID *string, fields ...string) (map[string]any, error) {
	projected := make([]any, 0, len(items))
	for _, item := range items {
		row, err := project(item, fields...)
		if err != nil {
			return nil, err
		}
		projected = append(projected, row)
	}
	result := map[string]any{"items": projected}
	if next != nil && *next != "" {
		result["nextPage"] = *next
	}
	if requestID != nil {
		result["requestId"] = *requestID
	}
	return result, nil
}

func project(value any, fields ...string) (map[string]any, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var source map[string]any
	if err := json.Unmarshal(data, &source); err != nil {
		return nil, err
	}
	result := make(map[string]any, len(fields))
	for _, field := range fields {
		if v, ok := source[field]; ok && v != nil {
			result[field] = v
		}
	}
	return result, nil
}

func registerList[T any](r *Registry, id, area, summary string, options func(T) listArgs, call func(context.Context, T, *int) (map[string]any, error)) {
	add(r, operation{ID: id, Area: area, Class: "read", Summary: summary, Fields: []string{"items", "nextPage", "requestId"}}, func(ctx context.Context, in T) (map[string]any, error) {
		args := options(in)
		if err := r.CheckCompartment(args.CompartmentID); err != nil {
			return nil, err
		}
		limit, err := pageLimit(args.Limit)
		if err != nil {
			return nil, err
		}
		return call(ctx, in, limit)
	})
}

func basicList(in listArgs) listArgs { return in }

type listImagesArgs struct {
	listArgs
	DisplayName            string `json:"displayName,omitempty"`
	OperatingSystem        string `json:"operatingSystem,omitempty"`
	OperatingSystemVersion string `json:"operatingSystemVersion,omitempty"`
	Shape                  string `json:"shape,omitempty"`
}

type listShapesArgs struct {
	listArgs
	AvailabilityDomain string `json:"availabilityDomain,omitempty"`
	ImageId            string `json:"imageId,omitempty"`
	Shape              string `json:"shape,omitempty"`
}

type listVnicAttachmentsArgs struct {
	listArgs
	InstanceId string `json:"instanceId,omitempty"`
}

func registerComputeReads(r *Registry, client *core.ComputeClient) {
	registerList(r, "core.ComputeClient.ListImages", "compute", "List os inventory", func(in listImagesArgs) listArgs { return in.listArgs }, func(ctx context.Context, in listImagesArgs, limit *int) (map[string]any, error) {

		res, err := client.ListImages(ctx, core.ListImagesRequest{CompartmentId: &in.CompartmentID, Limit: limit, Page: optional(in.Page), DisplayName: optional(in.DisplayName), OperatingSystem: optional(in.OperatingSystem), OperatingSystemVersion: optional(in.OperatingSystemVersion), Shape: optional(in.Shape)})
		if err != nil {
			return nil, serviceError(err)
		}
		return listPage(res.Items, res.OpcNextPage, res.OpcRequestId, "id", "displayName", "lifecycleState", "operatingSystem", "operatingSystemVersion")
	})
	registerList(r, "core.ComputeClient.ListShapes", "compute", "List shape inventory", func(in listShapesArgs) listArgs { return in.listArgs }, func(ctx context.Context, in listShapesArgs, limit *int) (map[string]any, error) {

		res, err := client.ListShapes(ctx, core.ListShapesRequest{CompartmentId: &in.CompartmentID, Limit: limit, Page: optional(in.Page), AvailabilityDomain: optional(in.AvailabilityDomain), ImageId: optional(in.ImageId), Shape: optional(in.Shape)})
		if err != nil {
			return nil, serviceError(err)
		}
		return listPage(res.Items, res.OpcNextPage, res.OpcRequestId, "shape", "ocpus", "memoryInGBs", "processorDescription")
	})
	registerList(r, "core.ComputeClient.ListVnicAttachments", "compute", "List VNIC attachment inventory", func(in listVnicAttachmentsArgs) listArgs { return in.listArgs }, func(ctx context.Context, in listVnicAttachmentsArgs, limit *int) (map[string]any, error) {

		res, err := client.ListVnicAttachments(ctx, core.ListVnicAttachmentsRequest{CompartmentId: &in.CompartmentID, Limit: limit, Page: optional(in.Page), InstanceId: optional(in.InstanceId)})
		if err != nil {
			return nil, serviceError(err)
		}
		return listPage(res.Items, res.OpcNextPage, res.OpcRequestId, "id", "vnicId", "instanceId", "lifecycleState", "availabilityDomain")
	})
}

type listSubnetsArgs struct {
	listArgs
	VcnId string `json:"vcnId,omitempty"`
}

type listInternetGatewaysArgs struct {
	listArgs
	VcnId string `json:"vcnId,omitempty"`
}

type listNatGatewaysArgs struct {
	listArgs
	VcnId string `json:"vcnId,omitempty"`
}

type listServiceGatewaysArgs struct {
	listArgs
	VcnId string `json:"vcnId,omitempty"`
}

type listRouteTablesArgs struct {
	listArgs
	VcnId string `json:"vcnId,omitempty"`
}

type listNetworkSecurityGroupsArgs struct {
	listArgs
	VcnId string `json:"vcnId,omitempty"`
}

func registerNetworkReads(r *Registry, client *core.VirtualNetworkClient) {
	registerList(r, "core.VirtualNetworkClient.ListVcns", "networking", "List VCN inventory", basicList, func(ctx context.Context, in listArgs, limit *int) (map[string]any, error) {

		res, err := client.ListVcns(ctx, core.ListVcnsRequest{CompartmentId: &in.CompartmentID, Limit: limit, Page: optional(in.Page)})
		if err != nil {
			return nil, serviceError(err)
		}
		return listPage(res.Items, res.OpcNextPage, res.OpcRequestId, "id", "displayName", "lifecycleState", "cidrBlocks", "defaultRouteTableId", "defaultSecurityListId")
	})
	registerList(r, "core.VirtualNetworkClient.ListSubnets", "networking", "List subnet inventory", func(in listSubnetsArgs) listArgs { return in.listArgs }, func(ctx context.Context, in listSubnetsArgs, limit *int) (map[string]any, error) {

		res, err := client.ListSubnets(ctx, core.ListSubnetsRequest{CompartmentId: &in.CompartmentID, Limit: limit, Page: optional(in.Page), VcnId: optional(in.VcnId)})
		if err != nil {
			return nil, serviceError(err)
		}
		return listPage(res.Items, res.OpcNextPage, res.OpcRequestId, "id", "displayName", "lifecycleState", "vcnId", "cidrBlock", "routeTableId", "prohibitPublicIpOnVnic", "prohibitInternetIngress")
	})
	registerList(r, "core.VirtualNetworkClient.ListInternetGateways", "networking", "List internet gateway inventory", func(in listInternetGatewaysArgs) listArgs { return in.listArgs }, func(ctx context.Context, in listInternetGatewaysArgs, limit *int) (map[string]any, error) {

		res, err := client.ListInternetGateways(ctx, core.ListInternetGatewaysRequest{CompartmentId: &in.CompartmentID, Limit: limit, Page: optional(in.Page), VcnId: optional(in.VcnId)})
		if err != nil {
			return nil, serviceError(err)
		}
		return listPage(res.Items, res.OpcNextPage, res.OpcRequestId, "id", "displayName", "lifecycleState", "vcnId", "isEnabled")
	})
	registerList(r, "core.VirtualNetworkClient.ListNatGateways", "networking", "List NAT gateway inventory", func(in listNatGatewaysArgs) listArgs { return in.listArgs }, func(ctx context.Context, in listNatGatewaysArgs, limit *int) (map[string]any, error) {

		res, err := client.ListNatGateways(ctx, core.ListNatGatewaysRequest{CompartmentId: &in.CompartmentID, Limit: limit, Page: optional(in.Page), VcnId: optional(in.VcnId)})
		if err != nil {
			return nil, serviceError(err)
		}
		return listPage(res.Items, res.OpcNextPage, res.OpcRequestId, "id", "displayName", "lifecycleState", "vcnId", "natIp", "blockTraffic")
	})
	registerList(r, "core.VirtualNetworkClient.ListServiceGateways", "networking", "List service gateway inventory", func(in listServiceGatewaysArgs) listArgs { return in.listArgs }, func(ctx context.Context, in listServiceGatewaysArgs, limit *int) (map[string]any, error) {

		res, err := client.ListServiceGateways(ctx, core.ListServiceGatewaysRequest{CompartmentId: &in.CompartmentID, Limit: limit, Page: optional(in.Page), VcnId: optional(in.VcnId)})
		if err != nil {
			return nil, serviceError(err)
		}
		return listPage(res.Items, res.OpcNextPage, res.OpcRequestId, "id", "displayName", "lifecycleState", "vcnId", "services", "blockTraffic")
	})
	registerList(r, "core.VirtualNetworkClient.ListRouteTables", "networking", "List route table inventory", func(in listRouteTablesArgs) listArgs { return in.listArgs }, func(ctx context.Context, in listRouteTablesArgs, limit *int) (map[string]any, error) {

		res, err := client.ListRouteTables(ctx, core.ListRouteTablesRequest{CompartmentId: &in.CompartmentID, Limit: limit, Page: optional(in.Page), VcnId: optional(in.VcnId)})
		if err != nil {
			return nil, serviceError(err)
		}
		return listPage(res.Items, res.OpcNextPage, res.OpcRequestId, "id", "displayName", "lifecycleState", "vcnId", "routeRules")
	})
	registerList(r, "core.VirtualNetworkClient.ListNetworkSecurityGroups", "networking", "List network security group inventory", func(in listNetworkSecurityGroupsArgs) listArgs { return in.listArgs }, func(ctx context.Context, in listNetworkSecurityGroupsArgs, limit *int) (map[string]any, error) {

		res, err := client.ListNetworkSecurityGroups(ctx, core.ListNetworkSecurityGroupsRequest{CompartmentId: &in.CompartmentID, Limit: limit, Page: optional(in.Page), VcnId: optional(in.VcnId)})
		if err != nil {
			return nil, serviceError(err)
		}
		return listPage(res.Items, res.OpcNextPage, res.OpcRequestId, "id", "displayName", "lifecycleState", "vcnId")
	})
}

type listVolumesArgs struct {
	listArgs
	AvailabilityDomain string `json:"availabilityDomain,omitempty"`
}

func registerBlockReads(r *Registry, client *core.BlockstorageClient) {
	registerList(r, "core.BlockstorageClient.ListVolumes", "storage", "List block volume inventory", func(in listVolumesArgs) listArgs { return in.listArgs }, func(ctx context.Context, in listVolumesArgs, limit *int) (map[string]any, error) {

		res, err := client.ListVolumes(ctx, core.ListVolumesRequest{CompartmentId: &in.CompartmentID, Limit: limit, Page: optional(in.Page), AvailabilityDomain: optional(in.AvailabilityDomain)})
		if err != nil {
			return nil, serviceError(err)
		}
		return listPage(res.Items, res.OpcNextPage, res.OpcRequestId, "id", "displayName", "lifecycleState", "sizeInGBs", "availabilityDomain")
	})
}

func registerLBReads(r *Registry, client *loadbalancer.LoadBalancerClient) {
	registerList(r, "loadbalancer.LoadBalancerClient.ListLoadBalancers", "networking", "List load balancer inventory", basicList, func(ctx context.Context, in listArgs, limit *int) (map[string]any, error) {
		n := int64(*limit)

		res, err := client.ListLoadBalancers(ctx, loadbalancer.ListLoadBalancersRequest{CompartmentId: &in.CompartmentID, Limit: &n, Page: optional(in.Page)})
		if err != nil {
			return nil, serviceError(err)
		}
		return listPage(res.Items, res.OpcNextPage, res.OpcRequestId, "id", "displayName", "lifecycleState", "ipAddresses", "isPrivate", "shapeName")
	})
}

func registerNLBReads(r *Registry, client *networkloadbalancer.NetworkLoadBalancerClient) {
	registerList(r, "networkloadbalancer.NetworkLoadBalancerClient.ListNetworkLoadBalancers", "networking", "List network load balancer inventory", basicList, func(ctx context.Context, in listArgs, limit *int) (map[string]any, error) {

		res, err := client.ListNetworkLoadBalancers(ctx, networkloadbalancer.ListNetworkLoadBalancersRequest{CompartmentId: &in.CompartmentID, Limit: limit, Page: optional(in.Page)})
		if err != nil {
			return nil, serviceError(err)
		}
		return listPage(res.NetworkLoadBalancerCollection.Items, res.OpcNextPage, res.OpcRequestId, "id", "displayName", "lifecycleState", "ipAddresses", "isPrivate")
	})
}

type listNodePoolsArgs struct {
	listArgs
	ClusterId string `json:"clusterId,omitempty"`
}

func registerOKEReads(r *Registry, client *containerengine.ContainerEngineClient) {
	registerList(r, "containerengine.ContainerEngineClient.ListClusters", "containers", "List OKE cluster inventory", basicList, func(ctx context.Context, in listArgs, limit *int) (map[string]any, error) {

		res, err := client.ListClusters(ctx, containerengine.ListClustersRequest{CompartmentId: &in.CompartmentID, Limit: limit, Page: optional(in.Page)})
		if err != nil {
			return nil, serviceError(err)
		}
		return listPage(res.Items, res.OpcNextPage, res.OpcRequestId, "id", "name", "lifecycleState", "kubernetesVersion", "vcnId")
	})
	registerList(r, "containerengine.ContainerEngineClient.ListNodePools", "containers", "List OKE node pool inventory", func(in listNodePoolsArgs) listArgs { return in.listArgs }, func(ctx context.Context, in listNodePoolsArgs, limit *int) (map[string]any, error) {

		res, err := client.ListNodePools(ctx, containerengine.ListNodePoolsRequest{CompartmentId: &in.CompartmentID, Limit: limit, Page: optional(in.Page), ClusterId: optional(in.ClusterId)})
		if err != nil {
			return nil, serviceError(err)
		}
		return listPage(res.Items, res.OpcNextPage, res.OpcRequestId, "id", "name", "lifecycleState", "clusterId", "kubernetesVersion", "nodeShape")
	})
}

func registerFunctionReads(r *Registry, client *functions.FunctionsManagementClient) {
	registerList(r, "functions.FunctionsManagementClient.ListApplications", "delivery", "List Functions application inventory", basicList, func(ctx context.Context, in listArgs, limit *int) (map[string]any, error) {

		res, err := client.ListApplications(ctx, functions.ListApplicationsRequest{CompartmentId: &in.CompartmentID, Limit: limit, Page: optional(in.Page)})
		if err != nil {
			return nil, serviceError(err)
		}
		return listPage(res.Items, res.OpcNextPage, res.OpcRequestId, "id", "displayName", "lifecycleState", "shape")
	})
}

func registerDatabaseReads(r *Registry, client *database.DatabaseClient) {
	registerList(r, "database.DatabaseClient.ListDbSystems", "databases", "List DB system inventory", basicList, func(ctx context.Context, in listArgs, limit *int) (map[string]any, error) {

		res, err := client.ListDbSystems(ctx, database.ListDbSystemsRequest{CompartmentId: &in.CompartmentID, Limit: limit, Page: optional(in.Page)})
		if err != nil {
			return nil, serviceError(err)
		}
		return listPage(res.Items, res.OpcNextPage, res.OpcRequestId, "id", "displayName", "lifecycleState", "shape", "databaseEdition", "availabilityDomain")
	})
	registerList(r, "database.DatabaseClient.ListAutonomousDatabases", "databases", "List Autonomous Database inventory", basicList, func(ctx context.Context, in listArgs, limit *int) (map[string]any, error) {

		res, err := client.ListAutonomousDatabases(ctx, database.ListAutonomousDatabasesRequest{CompartmentId: &in.CompartmentID, Limit: limit, Page: optional(in.Page)})
		if err != nil {
			return nil, serviceError(err)
		}
		return listPage(res.Items, res.OpcNextPage, res.OpcRequestId, "id", "displayName", "lifecycleState", "dbName", "dbWorkload", "dbVersion")
	})
}

func registerVaultReads(r *Registry, client *keymanagement.KmsVaultClient) {
	registerList(r, "keymanagement.KmsVaultClient.ListVaults", "security", "List vault inventory", basicList, func(ctx context.Context, in listArgs, limit *int) (map[string]any, error) {

		res, err := client.ListVaults(ctx, keymanagement.ListVaultsRequest{CompartmentId: &in.CompartmentID, Limit: limit, Page: optional(in.Page)})
		if err != nil {
			return nil, serviceError(err)
		}
		return listPage(res.Items, res.OpcNextPage, res.OpcRequestId, "id", "displayName", "lifecycleState", "vaultType")
	})
}

func registerAlarmReads(r *Registry, client *monitoring.MonitoringClient) {
	registerList(r, "monitoring.MonitoringClient.ListAlarms", "observability", "List alarm inventory", basicList, func(ctx context.Context, in listArgs, limit *int) (map[string]any, error) {

		res, err := client.ListAlarms(ctx, monitoring.ListAlarmsRequest{CompartmentId: &in.CompartmentID, Limit: limit, Page: optional(in.Page)})
		if err != nil {
			return nil, serviceError(err)
		}
		return listPage(res.Items, res.OpcNextPage, res.OpcRequestId, "id", "displayName", "lifecycleState", "isEnabled", "severity")
	})
}
