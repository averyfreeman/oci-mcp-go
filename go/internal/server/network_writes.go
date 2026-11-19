package server

import (
	"context"
	"errors"
	"net/netip"

	"github.com/oracle/oci-go-sdk/v65/common"
	"github.com/oracle/oci-go-sdk/v65/core"
)

var privateNetworks = []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("172.16.0.0/12"), netip.MustParsePrefix("192.168.0.0/16")}

func privateCIDR(cidr string) (netip.Prefix, error) {
	prefix, err := netip.ParsePrefix(cidr)
	if err == nil && prefix == prefix.Masked() {
		for _, network := range privateNetworks {
			if prefix.Bits() >= network.Bits() && network.Contains(prefix.Addr()) {
				return prefix, nil
			}
		}
	}
	return netip.Prefix{}, errors.New("use a canonical RFC 1918 IPv4 CIDR")
}

type vcnArgs struct {
	scopedArgs
	Name string `json:"name"`
	CIDR string `json:"cidr"`
}
type vcnChildArgs struct {
	scopedArgs
	Name  string `json:"name"`
	VcnID string `json:"vcnId"`
}
type subnetArgs struct {
	vcnChildArgs
	CIDR string `json:"cidr"`
}

func (r *Registry) getVcn(ctx context.Context, client *core.VirtualNetworkClient, compartment, id string) (core.GetVcnResponse, error) {
	if err := r.CheckCompartment(compartment); err != nil {
		return core.GetVcnResponse{}, err
	}
	res, err := client.GetVcn(ctx, core.GetVcnRequest{VcnId: &id, RequestMetadata: requestMetadata()})
	if err != nil {
		return res, serviceError(err)
	}
	if err := r.scoped(compartment, res.CompartmentId); err != nil {
		return res, err
	}
	return res, nil
}

func registerNetworkWrites(r *Registry, client *core.VirtualNetworkClient) {
	addWrite(r, "core.VirtualNetworkClient.CreateVcn", "networking", "Create a private IPv4 VCN", func(_ context.Context, in vcnArgs) (map[string]any, error) {
		if err := r.CheckCompartment(in.CompartmentID); err != nil {
			return nil, err
		}
		if err := validateName(in.Name); err != nil {
			return nil, err
		}
		prefix, err := privateCIDR(in.CIDR)
		if err != nil || prefix.Bits() < 16 || prefix.Bits() > 30 {
			return nil, errors.New("VCN requires a private IPv4 CIDR with prefix length 16–30")
		}
		return map[string]any{"ipv6Enabled": false}, nil
	}, func(ctx context.Context, in vcnArgs, _ map[string]any, id string) (map[string]any, error) {
		res, err := client.CreateVcn(ctx, core.CreateVcnRequest{CreateVcnDetails: core.CreateVcnDetails{CompartmentId: &in.CompartmentID, DisplayName: &in.Name, CidrBlocks: []string{in.CIDR}, IsIpv6Enabled: common.Bool(false)}, OpcRetryToken: &id, OpcRequestId: &id, RequestMetadata: requestMetadata()})
		if err != nil {
			return nil, writeError(err)
		}
		return effect(res.Id, res.OpcRequestId, nil, string(res.LifecycleState)), nil
	})
	addWrite(r, "core.VirtualNetworkClient.CreateSubnet", "networking", "Create a private IPv4 subnet inside a verified VCN", func(ctx context.Context, in subnetArgs) (map[string]any, error) {
		if err := validateName(in.Name); err != nil {
			return nil, err
		}
		prefix, err := privateCIDR(in.CIDR)
		if err != nil || prefix.Bits() > 30 {
			return nil, errors.New("subnet requires a private IPv4 CIDR with prefix length at most 30")
		}
		parent, err := r.getVcn(ctx, client, in.CompartmentID, in.VcnID)
		if err != nil {
			return nil, err
		}
		contained := false
		for _, candidate := range parent.CidrBlocks {
			rangePrefix, err := netip.ParsePrefix(candidate)
			if err == nil && rangePrefix.Bits() <= prefix.Bits() && rangePrefix.Contains(prefix.Addr()) {
				contained = true
				break
			}
		}
		if !contained {
			return nil, errors.New("subnet CIDR must be inside the VCN")
		}
		etag, err := requireETag(parent.Etag)
		if err != nil {
			return nil, err
		}
		return map[string]any{"vcnETag": etag, "publicIp": false, "internetIngress": false}, nil
	}, func(ctx context.Context, in subnetArgs, _ map[string]any, id string) (map[string]any, error) {
		res, err := client.CreateSubnet(ctx, core.CreateSubnetRequest{CreateSubnetDetails: core.CreateSubnetDetails{CompartmentId: &in.CompartmentID, VcnId: &in.VcnID, DisplayName: &in.Name, CidrBlock: &in.CIDR, ProhibitPublicIpOnVnic: common.Bool(true), ProhibitInternetIngress: common.Bool(true)}, OpcRetryToken: &id, OpcRequestId: &id, RequestMetadata: requestMetadata()})
		if err != nil {
			return nil, writeError(err)
		}
		return effect(res.Id, res.OpcRequestId, nil, string(res.LifecycleState)), nil
	})
	addWrite(r, "core.VirtualNetworkClient.CreateNetworkSecurityGroup", "networking", "Create an empty network security group in a verified VCN", func(ctx context.Context, in vcnChildArgs) (map[string]any, error) {
		if err := validateName(in.Name); err != nil {
			return nil, err
		}
		parent, err := r.getVcn(ctx, client, in.CompartmentID, in.VcnID)
		if err != nil {
			return nil, err
		}
		etag, err := requireETag(parent.Etag)
		if err != nil {
			return nil, err
		}
		return map[string]any{"vcnETag": etag}, nil
	}, func(ctx context.Context, in vcnChildArgs, _ map[string]any, id string) (map[string]any, error) {
		res, err := client.CreateNetworkSecurityGroup(ctx, core.CreateNetworkSecurityGroupRequest{CreateNetworkSecurityGroupDetails: core.CreateNetworkSecurityGroupDetails{CompartmentId: &in.CompartmentID, VcnId: &in.VcnID, DisplayName: &in.Name}, OpcRetryToken: &id, OpcRequestId: &id, RequestMetadata: requestMetadata()})
		if err != nil {
			return nil, writeError(err)
		}
		return effect(res.Id, res.OpcRequestId, nil, string(res.LifecycleState)), nil
	})
	registerNetworkDelete(r, "DeleteVcn", "Delete one exact VCN after its dependencies have been removed", func(ctx context.Context, in scopedID) (*string, *string, error) {
		res, err := client.GetVcn(ctx, core.GetVcnRequest{VcnId: &in.ResourceID, RequestMetadata: requestMetadata()})
		return res.CompartmentId, res.Etag, err
	}, func(ctx context.Context, in scopedID, etag *string, id string) (*string, error) {
		res, err := client.DeleteVcn(ctx, core.DeleteVcnRequest{VcnId: &in.ResourceID, IfMatch: etag, OpcRequestId: &id, RequestMetadata: requestMetadata()})
		return res.OpcRequestId, err
	})
	registerNetworkDelete(r, "DeleteSubnet", "Delete one exact subnet with no attached resources", func(ctx context.Context, in scopedID) (*string, *string, error) {
		res, err := client.GetSubnet(ctx, core.GetSubnetRequest{SubnetId: &in.ResourceID, RequestMetadata: requestMetadata()})
		return res.CompartmentId, res.Etag, err
	}, func(ctx context.Context, in scopedID, etag *string, id string) (*string, error) {
		res, err := client.DeleteSubnet(ctx, core.DeleteSubnetRequest{SubnetId: &in.ResourceID, IfMatch: etag, OpcRequestId: &id, RequestMetadata: requestMetadata()})
		return res.OpcRequestId, err
	})
	registerNetworkDelete(r, "DeleteNetworkSecurityGroup", "Delete one exact network security group after detachment", func(ctx context.Context, in scopedID) (*string, *string, error) {
		res, err := client.GetNetworkSecurityGroup(ctx, core.GetNetworkSecurityGroupRequest{NetworkSecurityGroupId: &in.ResourceID, RequestMetadata: requestMetadata()})
		return res.CompartmentId, res.Etag, err
	}, func(ctx context.Context, in scopedID, etag *string, id string) (*string, error) {
		res, err := client.DeleteNetworkSecurityGroup(ctx, core.DeleteNetworkSecurityGroupRequest{NetworkSecurityGroupId: &in.ResourceID, IfMatch: etag, OpcRequestId: &id, RequestMetadata: requestMetadata()})
		return res.OpcRequestId, err
	})
	registerRules(r, client)
}

func registerNetworkDelete(r *Registry, method, summary string,
	get func(context.Context, scopedID) (*string, *string, error),
	remove func(context.Context, scopedID, *string, string) (*string, error),
) {
	addWrite(r, "core.VirtualNetworkClient."+method, "networking", summary, func(ctx context.Context, in scopedID) (map[string]any, error) {
		if err := r.CheckCompartment(in.CompartmentID); err != nil {
			return nil, err
		}
		compartment, version, err := get(ctx, in)
		if err != nil {
			return nil, serviceError(err)
		}
		if err := r.scoped(in.CompartmentID, compartment); err != nil {
			return nil, err
		}
		etag, err := requireETag(version)
		if err != nil {
			return nil, err
		}
		return map[string]any{"etag": etag}, nil
	}, func(ctx context.Context, in scopedID, before map[string]any, id string) (map[string]any, error) {
		req, err := remove(ctx, in, previewString(before, "etag"), id)
		if err != nil {
			return nil, writeError(err)
		}
		return effect(&in.ResourceID, req, nil, "deleteAccepted"), nil
	})
}
