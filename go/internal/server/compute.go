package server

import (
	"context"
	"errors"
	"fmt"

	"github.com/oracle/oci-go-sdk/v65/common"
	"github.com/oracle/oci-go-sdk/v65/core"
)

type listArgs struct {
	CompartmentID string `json:"compartmentId"`
	Limit         int    `json:"limit,omitempty"`
	Page          string `json:"page,omitempty"`
}

func pageLimit(limit int) (*int, error) {
	if limit == 0 {
		limit = 50
	}
	if limit < 1 || limit > 200 {
		return nil, errors.New("limit must be between 1 and 200")
	}
	return &limit, nil
}

func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func serviceError(err error) error {
	if svc, ok := common.IsServiceError(err); ok {
		return fmt.Errorf("OCI request failed (%d %s, request ID %s)", svc.GetHTTPStatusCode(), svc.GetCode(), svc.GetOpcRequestID())
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return errors.New("OCI request could not be completed")
}

func RegisterCompute(r *Registry, client *core.ComputeClient) {
	add(r, operation{ID: "core.ComputeClient.ListInstances", Area: "compute", Class: "read", Summary: "List compute instances in a compartment", Fields: []string{"items", "nextPage", "requestId"}}, func(ctx context.Context, in listArgs) (map[string]any, error) {
		if err := r.CheckCompartment(in.CompartmentID); err != nil {
			return nil, err
		}
		limit, err := pageLimit(in.Limit)
		if err != nil {
			return nil, err
		}
		res, err := client.ListInstances(ctx, core.ListInstancesRequest{CompartmentId: &in.CompartmentID, Limit: limit, Page: optional(in.Page)})
		if err != nil {
			return nil, serviceError(err)
		}
		return listPage(res.Items, res.OpcNextPage, res.OpcRequestId, "id", "displayName", "lifecycleState", "shape", "availabilityDomain")
	})
}
