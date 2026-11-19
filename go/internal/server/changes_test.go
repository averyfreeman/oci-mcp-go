package server

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"path/filepath"
	"testing"

	"github.com/sarthak-pansare/oci-mcp-server/go/internal/approval"
)

func TestUncertainWriteIsJournaledAndNeverReplayed(t *testing.T) {
	ctx := context.Background()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	store, err := approval.Open(filepath.Join(t.TempDir(), "journal.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	r := NewRegistry("tenancy", "region", []string{"allowed"})
	var calls int
	addWrite(r, "test.Client.UpdateThing", "test", "update",
		func(_ context.Context, in scopedArgs) (map[string]any, error) {
			return map[string]any{"version": "1"}, r.CheckCompartment(in.CompartmentID)
		},
		func(_ context.Context, _ scopedArgs, _ map[string]any, id string) (map[string]any, error) {
			calls++
			if id == "" {
				t.Error("request id missing")
			}
			return nil, &dispatchError{cause: errors.New("timed out"), uncertain: true}
		})
	e := &ChangeEngine{registry: r, store: store, publicKey: pub, instanceID: "instance", enabled: true}
	value, err := e.Handle(ctx, ExecuteInput{Mode: "prepare", Steps: []Step{{ID: "change", Operation: "test.Client.UpdateThing", Arguments: map[string]any{"compartmentId": "allowed"}}}})
	if err != nil {
		t.Fatal(err)
	}
	plan := value.(approval.Plan)
	signature, err := approval.Sign(plan, key)
	if err != nil {
		t.Fatal(err)
	}
	apply := ExecuteInput{Mode: "apply", PlanID: plan.ID, Signature: signature}
	value, err = e.Handle(ctx, apply)
	if err != nil || value.(approval.Plan).State != approval.StateUncertain {
		t.Fatalf("outcome = %v, %v", value, err)
	}
	if !containsJSON(value.(approval.Plan).Result, "requestId") {
		t.Fatal("journal omitted request ID")
	}
	if _, err := e.Handle(ctx, apply); err == nil || calls != 1 {
		t.Fatalf("replay = %v, calls = %d", err, calls)
	}
}

func TestAsyncWriteRequiresNewApprovalForRemainingSteps(t *testing.T) {
	ctx := context.Background()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	store, err := approval.Open(filepath.Join(t.TempDir(), "journal.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	r := NewRegistry("tenancy", "region", []string{"allowed"})
	var calls int
	addWrite(r, "test.Client.CreateThing", "test", "create",
		func(_ context.Context, in scopedArgs) (map[string]any, error) {
			return map[string]any{"version": "1"}, r.CheckCompartment(in.CompartmentID)
		},
		func(_ context.Context, _ scopedArgs, _ map[string]any, _ string) (map[string]any, error) {
			calls++
			return map[string]any{"workRequestId": "work-1"}, nil
		})
	e := &ChangeEngine{registry: r, store: store, publicKey: pub, instanceID: "instance", enabled: true,
		reconcile: func(_ context.Context, compartment, id string) (string, error) {
			if compartment != "allowed" || id != "work-1" {
				t.Fatalf("wrong work request %q %q", compartment, id)
			}
			return "SUCCEEDED", nil
		}}
	value, err := e.Handle(ctx, ExecuteInput{Mode: "prepare", Steps: []Step{
		{ID: "one", Operation: "test.Client.CreateThing", Arguments: map[string]any{"compartmentId": "allowed"}},
		{ID: "two", Operation: "test.Client.CreateThing", Arguments: map[string]any{"compartmentId": "allowed"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	plan := value.(approval.Plan)
	signature, err := approval.Sign(plan, key)
	if err != nil {
		t.Fatal(err)
	}
	value, err = e.Handle(ctx, ExecuteInput{Mode: "apply", PlanID: plan.ID, Signature: signature})
	if err != nil || value.(approval.Plan).State != approval.StateSubmitted || calls != 1 {
		t.Fatalf("outcome = %v, %v, calls=%d", value, err, calls)
	}
	value, err = e.Handle(ctx, ExecuteInput{Mode: "status", PlanID: plan.ID})
	if err != nil || !containsJSON(value, "partial") || !containsJSON(value, `"remaining":["two"]`) || !containsJSON(value, "SUCCEEDED") {
		t.Fatalf("status = %v, %v", value, err)
	}
	if calls != 1 {
		t.Fatalf("reconciliation dispatched %d writes", calls)
	}
}
