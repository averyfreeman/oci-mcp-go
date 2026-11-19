package server

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/sarthak-pansare/oci-mcp-server/go/internal/approval"
)

type ChangeEngine struct {
	registry      *Registry
	store         *approval.Store
	publicKey     ed25519.PublicKey
	instanceID    string
	policyVersion string
	enabled       bool
	reconcile     func(context.Context, string, string) (string, error)
}

type preparedChange struct {
	Tenancy  string         `json:"tenancy"`
	Region   string         `json:"region"`
	Instance string         `json:"instance"`
	Steps    []preparedStep `json:"steps"`
}
type preparedStep struct {
	Step
	Summary       string         `json:"summary"`
	Preconditions map[string]any `json:"preconditions"`
}
type changeReport struct {
	Steps     []changeStep `json:"steps"`
	Remaining []string     `json:"remaining,omitempty"`
}
type changeStep struct {
	ID          string         `json:"id"`
	Operation   string         `json:"operation"`
	Compartment string         `json:"compartment"`
	RequestID   string         `json:"requestId"`
	State       string         `json:"state"`
	Result      map[string]any `json:"result,omitempty"`
	Error       string         `json:"error,omitempty"`
}

func (e *ChangeEngine) binding() string {
	details := struct {
		Version, Instance, Tenancy, Region string
		Compartments                       []string
		Operations                         []operation
		PublicKey                          []byte
	}{
		Version: e.policyVersion, Instance: e.instanceID, Tenancy: e.registry.tenancy, Region: e.registry.region,
		Compartments: orderedCompartments(e.registry), PublicKey: []byte(e.publicKey),
	}
	for _, id := range e.registry.IDs() {
		details.Operations = append(details.Operations, e.registry.operations[id])
	}
	raw, err := json.Marshal(details)
	if err != nil {
		panic(err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func (e *ChangeEngine) Handle(ctx context.Context, in ExecuteInput) (any, error) {
	switch in.Mode {
	case "prepare":
		if !e.enabled {
			return nil, errors.New("write execution is disabled")
		}
		return e.prepare(ctx, in)
	case "apply":
		if !e.enabled {
			return nil, errors.New("write execution is disabled")
		}
		if in.PlanID == "" || in.Signature == "" || len(in.Steps) != 0 {
			return nil, errors.New("apply requires planId and signature")
		}
		return e.apply(ctx, in)
	case "status":
		if in.PlanID == "" || in.Signature != "" || len(in.Steps) != 0 {
			return nil, errors.New("status requires only planId")
		}
		return e.status(ctx, in.PlanID)
	default:
		return nil, errors.New("mode must be run, prepare, apply, or status")
	}
}

func (e *ChangeEngine) prepare(ctx context.Context, in ExecuteInput) (approval.Plan, error) {
	if len(in.Steps) == 0 || len(in.Steps) > 10 || in.PlanID != "" || in.Signature != "" {
		return approval.Plan{}, errors.New("prepare requires 1–10 concrete write steps")
	}
	preview := preparedChange{Tenancy: e.registry.tenancy, Region: e.registry.region, Instance: e.instanceID}
	seen := map[string]bool{}
	for _, step := range in.Steps {
		op, ok := e.registry.operations[step.Operation]
		if !ok || op.Class != "write" || step.ID == "" || len(step.ID) > 64 || strings.Contains(step.ID, ".") || seen[step.ID] || len(step.Fields) != 0 {
			return approval.Plan{}, errors.New("steps need unique IDs without dots, enabled write operations, concrete arguments, and no field projection")
		}
		seen[step.ID] = true
		if err := op.validate(step.Arguments); err != nil {
			return approval.Plan{}, fmt.Errorf("%s arguments do not match its input schema", op.ID)
		}
		scope, _ := step.Arguments["compartmentId"].(string)
		if err := e.registry.CheckCompartment(scope); err != nil {
			return approval.Plan{}, err
		}
		before, err := op.prepare(ctx, step.Arguments)
		if err != nil {
			return approval.Plan{}, err
		}
		preview.Steps = append(preview.Steps, preparedStep{Step: step, Summary: op.Summary, Preconditions: before})
	}
	raw, err := json.Marshal(preview)
	if err != nil {
		return approval.Plan{}, err
	}
	if len(raw) > 24<<10 {
		return approval.Plan{}, errors.New("preview exceeds 24 KiB; prepare fewer steps")
	}
	return e.store.Prepare(ctx, e.binding(), raw)
}

func (e *ChangeEngine) apply(ctx context.Context, in ExecuteInput) (approval.Plan, error) {
	plan, err := e.store.Claim(ctx, in.PlanID, e.binding(), in.Signature, e.publicKey)
	if err != nil {
		return approval.Plan{}, err
	}
	var preview preparedChange
	if err := json.Unmarshal(plan.Preview, &preview); err != nil {
		return approval.Plan{}, err
	}
	report := changeReport{}
	for _, step := range preview.Steps {
		report.Remaining = append(report.Remaining, step.ID)
	}
	final := approval.StateSucceeded
	for _, step := range preview.Steps {
		op, ok := e.registry.operations[step.Operation]
		scope, _ := step.Arguments["compartmentId"].(string)
		if !ok || op.apply == nil || e.registry.CheckCompartment(scope) != nil {
			return approval.Plan{}, errors.New("approved operation is no longer available")
		}
		sum := sha256.Sum256([]byte(plan.ID + "." + step.ID))
		item := changeStep{ID: step.ID, Operation: step.Operation, Compartment: scope, RequestID: hex.EncodeToString(sum[:]), State: "dispatching"}
		report.Steps = append(report.Steps, item)
		report.Remaining = report.Remaining[1:]
		index := len(report.Steps) - 1
		data, err := json.Marshal(report)
		if err != nil {
			return approval.Plan{}, err
		}
		if err := e.store.Progress(ctx, plan.ID, data); err != nil {
			return approval.Plan{}, err
		}

		item.Result, err = op.apply(ctx, step.Arguments, step.Preconditions, item.RequestID)
		item.State = "accepted"
		if err != nil {
			item.State, final = "failed", approval.StateFailed
			var dispatch *dispatchError
			if errors.As(err, &dispatch) && dispatch.uncertain {
				item.State, final = "uncertain", approval.StateUncertain
			}
			item.Error = err.Error()
		} else if workID, ok := item.Result["workRequestId"].(string); ok && workID != "" {
			item.State, final = "submitted", approval.StateSubmitted
		}
		report.Steps[index] = item
		data, err = json.Marshal(report)
		if err != nil {
			return approval.Plan{}, err
		}
		recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		err = e.store.Progress(recordCtx, plan.ID, data)
		cancel()
		if err != nil {
			return approval.Plan{}, err
		}
		if final != approval.StateSucceeded {
			break
		}
	}
	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	raw, err := json.Marshal(report)
	if err != nil {
		return approval.Plan{}, err
	}
	if err := e.store.Record(recordCtx, plan.ID, final, raw); err != nil {
		return approval.Plan{}, err
	}
	return e.store.Get(recordCtx, plan.ID)
}

func (e *ChangeEngine) status(ctx context.Context, planID string) (any, error) {
	plan, err := e.store.Get(ctx, planID)
	if err != nil {
		return nil, err
	}
	var preview preparedChange
	if err := json.Unmarshal(plan.Preview, &preview); err != nil {
		return nil, err
	}
	if preview.Instance != e.instanceID || preview.Tenancy != e.registry.tenancy || preview.Region != e.registry.region {
		return nil, errors.New("plan belongs to a different server scope")
	}
	for _, step := range preview.Steps {
		scope, _ := step.Arguments["compartmentId"].(string)
		if err := e.registry.CheckCompartment(scope); err != nil {
			return nil, err
		}
	}
	if plan.State == approval.StatePartial {
		return map[string]any{"plan": plan, "recovery": "Prepare a new plan for the remaining steps."}, nil
	}
	// A dispatch can finish just before the process crashes. After its dispatch
	// window closes, use any persisted work-request ID for reconciliation.
	abandoned := plan.State == approval.StateDispatching && time.Now().After(plan.ExpiresAt.Add(time.Minute))
	if (plan.State == approval.StateSubmitted || abandoned) && len(plan.Result) > 0 && e.reconcile != nil {
		var report changeReport
		if err := json.Unmarshal(plan.Result, &report); err != nil {
			return nil, err
		}
		if len(report.Steps) == 0 {
			return nil, errors.New("journaled work request has no step")
		}
		last := &report.Steps[len(report.Steps)-1]
		workID, _ := last.Result["workRequestId"].(string)
		if workID == "" {
			return unresolvedPlan(plan), nil
		}
		state, err := e.reconcile(ctx, last.Compartment, workID)
		if err != nil {
			return map[string]any{"plan": plan, "reconciliationError": err.Error()}, nil
		}
		last.Result["workRequestState"] = state
		plan.State = approval.StateSubmitted
		switch state {
		case "SUCCEEDED":
			last.State, plan.State = "succeeded", approval.StateSucceeded
			if len(report.Remaining) > 0 {
				plan.State = approval.StatePartial
			}
		case "FAILED", "CANCELED":
			last.State, plan.State = "failed", approval.StateFailed
		}
		if err := e.recordStatus(ctx, plan, report); err != nil {
			return nil, err
		}
		updated, err := e.store.Get(ctx, planID)
		if err != nil {
			return nil, err
		}
		if updated.State == approval.StatePartial {
			return map[string]any{"plan": updated, "recovery": "Prepare a new plan for the remaining steps."}, nil
		}
		return updated, nil
	}
	if plan.State == approval.StateDispatching || plan.State == approval.StateUncertain {
		return unresolvedPlan(plan), nil
	}
	return plan, nil
}

func unresolvedPlan(plan approval.Plan) map[string]any {
	return map[string]any{"plan": plan, "recovery": "Inspect the target and OCI request IDs before preparing another change. This plan cannot be replayed."}
}

func (e *ChangeEngine) recordStatus(ctx context.Context, plan approval.Plan, report changeReport) error {
	raw, err := json.Marshal(report)
	if err != nil {
		return err
	}
	err = e.store.Record(ctx, plan.ID, plan.State, raw)
	if errors.Is(err, approval.ErrConflict) {
		return nil
	} // A concurrent status call already reconciled the request.
	return err
}
