package server

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/oracle/oci-go-sdk/v65/common"
	"github.com/oracle/oci-go-sdk/v65/core"
)

type tcpRuleArgs struct {
	scopedID
	CIDR string `json:"sourceCidr"`
	Port int    `json:"port"`
}
type deleteRuleArgs struct {
	scopedID
	RuleID string `json:"ruleId"`
}
type routeArgs struct {
	scopedID
	Destination  string `json:"destination"`
	NatGatewayID string `json:"natGatewayId"`
}

func (r *Registry) checkNSG(ctx context.Context, client *core.VirtualNetworkClient, in scopedID) (core.GetNetworkSecurityGroupResponse, error) {
	if err := r.CheckCompartment(in.CompartmentID); err != nil {
		return core.GetNetworkSecurityGroupResponse{}, err
	}
	res, err := client.GetNetworkSecurityGroup(ctx, core.GetNetworkSecurityGroupRequest{NetworkSecurityGroupId: &in.ResourceID, RequestMetadata: requestMetadata()})
	if err != nil {
		return res, serviceError(err)
	}
	if err := r.scoped(in.CompartmentID, res.CompartmentId); err != nil {
		return res, err
	}
	return res, nil
}

func registerNSGRead(r *Registry, client *core.VirtualNetworkClient) {
	registerList(r, "core.VirtualNetworkClient.ListNetworkSecurityGroupSecurityRules", "networking", "List rules in a verified network security group", func(in listChildrenArgs) listArgs { return in.listArgs }, func(ctx context.Context, in listChildrenArgs, limit *int) (map[string]any, error) {
		if _, err := r.checkNSG(ctx, client, scopedID{scopedArgs: scopedArgs{in.CompartmentID}, ResourceID: in.ResourceID}); err != nil {
			return nil, err
		}
		res, err := client.ListNetworkSecurityGroupSecurityRules(ctx, core.ListNetworkSecurityGroupSecurityRulesRequest{NetworkSecurityGroupId: &in.ResourceID, Limit: limit, Page: optional(in.Page)})
		if err != nil {
			return nil, serviceError(err)
		}
		return listPage(res.Items, res.OpcNextPage, res.OpcRequestId, "id", "direction", "protocol", "source", "destination", "sourceType", "destinationType", "tcpOptions", "udpOptions")
	})
}

func registerRules(r *Registry, client *core.VirtualNetworkClient) {
	addWrite(r, "core.VirtualNetworkClient.AddNetworkSecurityGroupSecurityRules", "networking", "Add one stateful TCP ingress rule from a private CIDR to a verified NSG", func(ctx context.Context, in tcpRuleArgs) (map[string]any, error) {
		if _, err := privateCIDR(in.CIDR); err != nil {
			return nil, err
		}
		if in.Port < 1 || in.Port > 65535 {
			return nil, errors.New("port must be between 1 and 65535")
		}
		res, err := r.checkNSG(ctx, client, in.scopedID)
		if err != nil {
			return nil, err
		}
		etag, err := requireETag(res.Etag)
		if err != nil {
			return nil, err
		}
		return map[string]any{"nsgETag": etag, "vcnId": value(res.VcnId)}, nil
	}, func(ctx context.Context, in tcpRuleArgs, _ map[string]any, id string) (map[string]any, error) {
		rule := core.AddSecurityRuleDetails{Direction: core.AddSecurityRuleDetailsDirectionIngress, Source: &in.CIDR, SourceType: core.AddSecurityRuleDetailsSourceTypeCidrBlock, Protocol: common.String("6"), IsStateless: common.Bool(false), TcpOptions: &core.TcpOptions{DestinationPortRange: &core.PortRange{Min: &in.Port, Max: &in.Port}}}
		res, err := client.AddNetworkSecurityGroupSecurityRules(ctx, core.AddNetworkSecurityGroupSecurityRulesRequest{NetworkSecurityGroupId: &in.ResourceID, AddNetworkSecurityGroupSecurityRulesDetails: core.AddNetworkSecurityGroupSecurityRulesDetails{SecurityRules: []core.AddSecurityRuleDetails{rule}}, OpcRequestId: &id, RequestMetadata: requestMetadata()})
		if err != nil {
			return nil, writeError(err)
		}
		var ruleID *string
		if len(res.SecurityRules) > 0 {
			ruleID = res.SecurityRules[0].Id
		}
		return effect(ruleID, res.OpcRequestId, nil, ""), nil
	})
	addWrite(r, "core.VirtualNetworkClient.RemoveNetworkSecurityGroupSecurityRules", "networking", "Remove one exact rule from a verified NSG", func(ctx context.Context, in deleteRuleArgs) (map[string]any, error) {
		res, err := r.checkNSG(ctx, client, in.scopedID)
		if err != nil {
			return nil, err
		}
		etag, err := requireETag(res.Etag)
		if err != nil {
			return nil, err
		}
		seen := map[string]bool{}
		for page := ""; ; {
			rules, err := client.ListNetworkSecurityGroupSecurityRules(ctx, core.ListNetworkSecurityGroupSecurityRulesRequest{NetworkSecurityGroupId: &in.ResourceID, Limit: common.Int(200), Page: optional(page), RequestMetadata: requestMetadata()})
			if err != nil {
				return nil, serviceError(err)
			}
			for _, rule := range rules.Items {
				if value(rule.Id) == in.RuleID && in.RuleID != "" {
					info, err := project(rule, "id", "direction", "protocol", "source", "destination", "sourceType", "destinationType", "tcpOptions", "udpOptions", "icmpOptions", "isStateless")
					if err != nil {
						return nil, err
					}
					return map[string]any{"etag": etag, "existingRule": info}, nil
				}
			}
			page = value(rules.OpcNextPage)
			if page == "" || seen[page] || len(seen) == 5 {
				break
			}
			seen[page] = true
		}
		return nil, errors.New("rule ID did not resolve within the verified NSG")
	}, func(ctx context.Context, in deleteRuleArgs, _ map[string]any, id string) (map[string]any, error) {
		res, err := client.RemoveNetworkSecurityGroupSecurityRules(ctx, core.RemoveNetworkSecurityGroupSecurityRulesRequest{NetworkSecurityGroupId: &in.ResourceID, RemoveNetworkSecurityGroupSecurityRulesDetails: core.RemoveNetworkSecurityGroupSecurityRulesDetails{SecurityRuleIds: []string{in.RuleID}}, OpcRequestId: &id, RequestMetadata: requestMetadata()})
		if err != nil {
			return nil, writeError(err)
		}
		return effect(&in.RuleID, res.OpcRequestId, nil, "removed"), nil
	})
	addWrite(r, "core.VirtualNetworkClient.UpdateRouteTable", "networking", "Upsert one private or default IPv4 route through a scoped NAT gateway and preserve other routes", func(ctx context.Context, in routeArgs) (map[string]any, error) {
		if in.Destination != "0.0.0.0/0" {
			if _, err := privateCIDR(in.Destination); err != nil {
				return nil, err
			}
		}
		if err := r.CheckCompartment(in.CompartmentID); err != nil {
			return nil, err
		}
		table, err := client.GetRouteTable(ctx, core.GetRouteTableRequest{RtId: &in.ResourceID, RequestMetadata: requestMetadata()})
		if err != nil {
			return nil, serviceError(err)
		}
		if err := r.scoped(in.CompartmentID, table.CompartmentId); err != nil {
			return nil, err
		}
		gateway, err := client.GetNatGateway(ctx, core.GetNatGatewayRequest{NatGatewayId: &in.NatGatewayID, RequestMetadata: requestMetadata()})
		if err != nil {
			return nil, serviceError(err)
		}
		if err := r.scoped(in.CompartmentID, gateway.CompartmentId); err != nil {
			return nil, err
		}
		if value(table.VcnId) == "" || value(table.VcnId) != value(gateway.VcnId) {
			return nil, errors.New("the gateway must belong to the route table's VCN")
		}
		etag, err := requireETag(table.Etag)
		if err != nil {
			return nil, err
		}
		for _, rule := range table.RouteRules {
			if rule.RouteType == core.RouteRuleRouteTypeLocal && value(rule.Destination) == in.Destination {
				return nil, errors.New("a local OCI route cannot be changed")
			}
		}
		return map[string]any{"etag": etag, "currentRules": table.RouteRules, "vcnId": value(table.VcnId)}, nil
	}, func(ctx context.Context, in routeArgs, before map[string]any, id string) (map[string]any, error) {
		raw, err := json.Marshal(before["currentRules"])
		if err != nil {
			return nil, err
		}
		var rules []core.RouteRule
		if err := json.Unmarshal(raw, &rules); err != nil {
			return nil, err
		}
		rules = slices.DeleteFunc(rules, func(rule core.RouteRule) bool {
			return value(rule.Destination) == in.Destination && rule.DestinationType == core.RouteRuleDestinationTypeCidrBlock
		})
		rules = append(rules, core.RouteRule{Destination: &in.Destination, DestinationType: core.RouteRuleDestinationTypeCidrBlock, NetworkEntityId: &in.NatGatewayID})
		res, err := client.UpdateRouteTable(ctx, core.UpdateRouteTableRequest{RtId: &in.ResourceID, IfMatch: previewString(before, "etag"), UpdateRouteTableDetails: core.UpdateRouteTableDetails{RouteRules: rules}, OpcRequestId: &id, RequestMetadata: requestMetadata()})
		if err != nil {
			return nil, writeError(err)
		}
		return effect(res.Id, res.OpcRequestId, nil, ""), nil
	})
}
