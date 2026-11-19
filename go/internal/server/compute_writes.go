package server

import (
	"bytes"
	"context"
	"errors"
	"golang.org/x/crypto/ssh"
	"slices"
	"strings"

	"github.com/oracle/oci-go-sdk/v65/common"
	"github.com/oracle/oci-go-sdk/v65/core"
)

func (r *Registry) scopedInstance(ctx context.Context, client *core.ComputeClient, in scopedID) (core.GetInstanceResponse, error) {
	if err := r.CheckCompartment(in.CompartmentID); err != nil {
		return core.GetInstanceResponse{}, err
	}
	res, err := client.GetInstance(ctx, core.GetInstanceRequest{InstanceId: &in.ResourceID, RequestMetadata: requestMetadata()})
	if err != nil {
		return res, serviceError(err)
	}
	if err := r.scoped(in.CompartmentID, res.CompartmentId); err != nil {
		return res, err
	}
	return res, nil
}

type instanceActionArgs struct {
	scopedID
	Action string `json:"action" jsonschema:"START, STOP, or SOFTRESET"`
}

type launchArgs struct {
	SSHKey string   `json:"sshPublicKey,omitempty"`
	NSGIDs []string `json:"nsgIds,omitempty"`
	scopedArgs
	Name               string  `json:"name"`
	SubnetID           string  `json:"subnetId"`
	ImageID            string  `json:"imageId"`
	Shape              string  `json:"shape"`
	AvailabilityDomain string  `json:"availabilityDomain"`
	OCPUs              float32 `json:"ocpus,omitempty"`
	MemoryGB           float32 `json:"memoryGb,omitempty"`
}

func registerComputeWrites(r *Registry, client *core.ComputeClient, network *core.VirtualNetworkClient) {
	checkInstance := func(ctx context.Context, in scopedID) (map[string]any, error) {
		res, err := r.scopedInstance(ctx, client, in)
		if err != nil {
			return nil, err
		}
		etag, err := requireETag(res.Etag)
		if err != nil {
			return nil, err
		}
		return map[string]any{"etag": etag, "state": res.LifecycleState}, nil
	}
	addWrite(r, "core.ComputeClient.UpdateInstance", "compute", "Merge approved free-form instance tags", func(ctx context.Context, in tagArgs) (map[string]any, error) {
		if err := validateTags(in.Tags); err != nil {
			return nil, err
		}
		res, err := r.scopedInstance(ctx, client, in.scopedID)
		if err != nil {
			return nil, err
		}
		etag, err := requireETag(res.Etag)
		if err != nil {
			return nil, err
		}
		// The prior values of touched tags inform the operator. Unrelated tags stay out of the journal.
		previous := map[string]string{}
		for key := range in.Tags {
			if val, ok := res.FreeformTags[key]; ok {
				previous[key] = val
			}
		}
		return map[string]any{"etag": etag, "touchedTagsBefore": previous}, nil
	}, func(ctx context.Context, in tagArgs, before map[string]any, requestID string) (map[string]any, error) {
		resource, err := r.scopedInstance(ctx, client, in.scopedID)
		if err != nil {
			return nil, err
		}
		etag := previewString(before, "etag")
		if etag == nil || value(resource.Etag) != *etag {
			return nil, errors.New("instance changed during apply")
		}
		res, err := client.UpdateInstance(ctx, core.UpdateInstanceRequest{InstanceId: &in.ResourceID, IfMatch: etag, OpcRequestId: &requestID, OpcRetryToken: &requestID, RequestMetadata: requestMetadata(), UpdateInstanceDetails: core.UpdateInstanceDetails{FreeformTags: mergeTags(resource.FreeformTags, in.Tags)}})
		if err != nil {
			return nil, writeError(err)
		}
		return effect(res.Id, res.OpcRequestId, res.OpcWorkRequestId, string(res.LifecycleState)), nil
	})
	addWrite(r, "core.ComputeClient.InstanceAction", "compute", "Start, stop, or soft-reset an instance", func(ctx context.Context, in instanceActionArgs) (map[string]any, error) {
		switch in.Action {
		case "START", "STOP", "SOFTRESET":
			return checkInstance(ctx, in.scopedID)
		default:
			return nil, errors.New("action must be START, STOP, or SOFTRESET")
		}
	}, func(ctx context.Context, in instanceActionArgs, before map[string]any, requestID string) (map[string]any, error) {
		res, err := client.InstanceAction(ctx, core.InstanceActionRequest{InstanceId: &in.ResourceID, Action: core.InstanceActionActionEnum(in.Action), IfMatch: previewString(before, "etag"), OpcRequestId: &requestID, OpcRetryToken: &requestID, RequestMetadata: requestMetadata()})
		if err != nil {
			return nil, writeError(err)
		}
		return effect(res.Id, res.OpcRequestId, nil, string(res.LifecycleState)), nil
	})
	addWrite(r, "core.ComputeClient.TerminateInstance", "compute", "Terminate an exact instance and preserve its boot and data volumes", checkInstance,
		func(ctx context.Context, in scopedID, before map[string]any, requestID string) (map[string]any, error) {
			res, err := client.TerminateInstance(ctx, core.TerminateInstanceRequest{InstanceId: &in.ResourceID, IfMatch: previewString(before, "etag"), PreserveBootVolume: common.Bool(true), PreserveDataVolumesCreatedAtLaunch: common.Bool(true), OpcRequestId: &requestID, RequestMetadata: requestMetadata()})
			if err != nil {
				return nil, writeError(err)
			}
			return effect(&in.ResourceID, res.OpcRequestId, res.OpcWorkRequestId, ""), nil
		})
	addWrite(r, "core.ComputeClient.LaunchInstance", "compute", "Launch an OCI image into an existing private subnet", func(ctx context.Context, in launchArgs) (map[string]any, error) {
		if err := r.CheckCompartment(in.CompartmentID); err != nil {
			return nil, err
		}
		if err := validateName(in.Name); err != nil {
			return nil, err
		}
		if in.OCPUs < 0 || in.MemoryGB < 0 || (in.OCPUs == 0) != (in.MemoryGB == 0) {
			return nil, errors.New("provide both positive flex shape sizes or omit both")
		}
		if len(in.Shape) > 100 || in.Shape == "" || in.ImageID == "" || in.AvailabilityDomain == "" || in.SubnetID == "" {
			return nil, errors.New("shape, imageId, subnetId and availabilityDomain are required")
		}
		subnet, err := network.GetSubnet(ctx, core.GetSubnetRequest{SubnetId: &in.SubnetID, RequestMetadata: requestMetadata()})
		if err != nil {
			return nil, serviceError(err)
		}
		if err := r.scoped(in.CompartmentID, subnet.CompartmentId); err != nil {
			return nil, err
		}
		if subnet.ProhibitPublicIpOnVnic == nil || !*subnet.ProhibitPublicIpOnVnic {
			return nil, errors.New("launch requires a private subnet")
		}
		etag, err := requireETag(subnet.Etag)
		if err != nil {
			return nil, err
		}
		if in.SSHKey != "" {
			if _, err := cleanPublicKey(in.SSHKey); err != nil {
				return nil, err
			}
		}
		if len(in.NSGIDs) > 5 {
			return nil, errors.New("use at most five network security groups")
		}
		nsgs := map[string]string{}
		for _, id := range in.NSGIDs {
			if id == "" || nsgs[id] != "" {
				return nil, errors.New("network security group IDs must be unique and nonempty")
			}
			nsg, err := r.checkNSG(ctx, network, scopedID{scopedArgs: in.scopedArgs, ResourceID: id})
			if err != nil {
				return nil, err
			}
			if value(nsg.VcnId) == "" || value(nsg.VcnId) != value(subnet.VcnId) {
				return nil, errors.New("network security group and subnet must belong to the same VCN")
			}
			nsgs[id], err = requireETag(nsg.Etag)
			if err != nil {
				return nil, err
			}
		}
		image, err := client.GetImage(ctx, core.GetImageRequest{ImageId: &in.ImageID, RequestMetadata: requestMetadata()})
		if err != nil {
			return nil, serviceError(err)
		}
		if value(image.CompartmentId) != "" && !r.compartments[*image.CompartmentId] {
			return nil, errors.New("image is outside configured scope")
		}
		if image.LifecycleState != core.ImageLifecycleStateAvailable {
			return nil, errors.New("image is not available")
		}
		return map[string]any{"subnetETag": etag, "vcnId": value(subnet.VcnId), "assignPublicIp": false, "nsgETags": nsgs, "imageName": value(image.DisplayName)}, nil
	}, func(ctx context.Context, in launchArgs, _ map[string]any, requestID string) (map[string]any, error) {
		details := core.LaunchInstanceDetails{CompartmentId: &in.CompartmentID, DisplayName: &in.Name,
			AvailabilityDomain: &in.AvailabilityDomain, Shape: &in.Shape,
			CreateVnicDetails: &core.CreateVnicDetails{SubnetId: &in.SubnetID, AssignPublicIp: common.Bool(false), NsgIds: slices.Clone(in.NSGIDs)},
			SourceDetails:     core.InstanceSourceViaImageDetails{ImageId: &in.ImageID}}
		if in.SSHKey != "" {
			key, err := cleanPublicKey(in.SSHKey)
			if err != nil {
				return nil, err
			}
			details.Metadata = map[string]string{"ssh_authorized_keys": key}
		}
		if in.OCPUs != 0 {
			details.ShapeConfig = &core.LaunchInstanceShapeConfigDetails{Ocpus: &in.OCPUs, MemoryInGBs: &in.MemoryGB}
		}
		res, err := client.LaunchInstance(ctx, core.LaunchInstanceRequest{LaunchInstanceDetails: details, OpcRetryToken: &requestID, OpcRequestId: &requestID, RequestMetadata: requestMetadata()})
		if err != nil {
			return nil, writeError(err)
		}
		return effect(res.Id, res.OpcRequestId, res.OpcWorkRequestId, string(res.LifecycleState)), nil
	})
}

func cleanPublicKey(input string) (string, error) {
	if len(input) > 8192 {
		return "", errors.New("SSH public key is too long")
	}
	key, _, options, rest, err := ssh.ParseAuthorizedKey([]byte(input))
	if err != nil || len(options) > 0 || len(bytes.TrimSpace(rest)) > 0 || strings.ContainsAny(strings.TrimSpace(input), "\r\n") {
		return "", errors.New("provide a single OpenSSH public key without authorized-key options")
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key))), nil
}
