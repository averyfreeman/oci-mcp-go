package approval

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestPrepareCanonicalizesPreviewAndReturnsExpiringPlan(t *testing.T) {
	store := openTestStore(t, filepath.Join(t.TempDir(), "approvals.sqlite"))

	plan, err := store.Prepare(context.Background(), "tenancy/compartment-a", json.RawMessage(` {"z": [2, 1], "a": 1} `))
	if err != nil {
		t.Fatalf("Prepare() error = %v", err)
	}
	if len(plan.ID) != 32 || strings.Trim(plan.ID, "0123456789abcdef") != "" {
		t.Errorf("Prepare() ID = %q, want 32 lowercase hex characters", plan.ID)
	}
	if len(plan.Digest) != 64 || strings.Trim(plan.Digest, "0123456789abcdef") != "" {
		t.Errorf("Prepare() Digest = %q, want SHA-256 hex", plan.Digest)
	}
	if plan.Binding != "tenancy/compartment-a" {
		t.Errorf("Prepare() Binding = %q", plan.Binding)
	}
	if plan.State != StatePrepared {
		t.Errorf("Prepare() State = %q, want %q", plan.State, StatePrepared)
	}
	if got, want := string(plan.Preview), `{"a":1,"z":[2,1]}`; got != want {
		t.Errorf("Prepare() Preview = %s, want canonical %s", got, want)
	}
	if !plan.ExpiresAt.After(time.Now()) || plan.ExpiresAt.After(time.Now().Add(10*time.Minute)) {
		t.Errorf("Prepare() ExpiresAt = %v, want a short future expiry", plan.ExpiresAt)
	}
}

func TestSignAndClaimBindApprovalToScopeAndPreventReplay(t *testing.T) {
	store := openTestStore(t, filepath.Join(t.TempDir(), "approvals.sqlite"))
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := store.Prepare(context.Background(), "scope-a", json.RawMessage(`{"operation":"tag"}`))
	if err != nil {
		t.Fatal(err)
	}
	signature, err := Sign(plan, privateKey)
	if err != nil {
		t.Fatalf("Sign() error = %v", err)
	}
	if _, err := store.Claim(context.Background(), plan.ID, "scope-b", signature, publicKey); !errors.Is(err, ErrBindingMismatch) {
		t.Errorf("Claim() with wrong binding error = %v, want ErrBindingMismatch", err)
	}
	if _, err := store.Claim(context.Background(), plan.ID, "scope-a", signature+"x", publicKey); !errors.Is(err, ErrInvalidSignature) {
		t.Errorf("Claim() with altered signature error = %v, want ErrInvalidSignature", err)
	}
	wrongPublicKey, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Claim(context.Background(), plan.ID, "scope-a", signature, wrongPublicKey); !errors.Is(err, ErrInvalidSignature) {
		t.Errorf("Claim() with wrong key error = %v, want ErrInvalidSignature", err)
	}
	if _, err := store.Claim(context.Background(), plan.ID, "scope-a", "not-a-signature", publicKey); !errors.Is(err, ErrInvalidSignature) {
		t.Errorf("Claim() with malformed signature error = %v, want ErrInvalidSignature", err)
	}

	claimed, err := store.Claim(context.Background(), plan.ID, "scope-a", signature, publicKey)
	if err != nil {
		t.Fatalf("Claim() error = %v", err)
	}
	if claimed.State != StateDispatching {
		t.Errorf("Claim() State = %q, want %q", claimed.State, StateDispatching)
	}
	if _, err := store.Claim(context.Background(), plan.ID, "scope-a", signature, publicKey); !errors.Is(err, ErrConflict) {
		t.Errorf("second Claim() error = %v, want ErrConflict", err)
	}
}

func TestSignRejectsPlanWhoseSignedFieldsWereChanged(t *testing.T) {
	store := openTestStore(t, filepath.Join(t.TempDir(), "approvals.sqlite"))
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := store.Prepare(context.Background(), "scope-a", json.RawMessage(`{"operation":"tag"}`))
	if err != nil {
		t.Fatal(err)
	}
	plan.Preview = json.RawMessage(`{"operation":"delete"}`)
	if _, err := Sign(plan, privateKey); err == nil {
		t.Fatal("Sign() accepted a plan with fields changed after Prepare()")
	}
}

func TestClaimRejectsExpiredPlan(t *testing.T) {
	store := openTestStore(t, filepath.Join(t.TempDir(), "approvals.sqlite"))
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := store.Prepare(context.Background(), "scope-a", json.RawMessage(`{"operation":"tag"}`))
	if err != nil {
		t.Fatal(err)
	}
	signature, err := Sign(plan, privateKey)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(context.Background(), `UPDATE plans SET expires_at = ? WHERE id = ?`, time.Now().Add(-time.Second).UnixNano(), plan.ID); err != nil {
		t.Fatalf("expire plan: %v", err)
	}
	if _, err := store.Claim(context.Background(), plan.ID, "scope-a", signature, publicKey); !errors.Is(err, ErrExpired) {
		t.Errorf("Claim() error = %v, want ErrExpired", err)
	}
}

func TestRecordSupportsUncertainDispatchAndReconciliation(t *testing.T) {
	store := openTestStore(t, filepath.Join(t.TempDir(), "approvals.sqlite"))
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := store.Prepare(context.Background(), "scope-a", json.RawMessage(`{"operation":"tag"}`))
	if err != nil {
		t.Fatal(err)
	}
	signature, err := Sign(plan, privateKey)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Claim(context.Background(), plan.ID, "scope-a", signature, publicKey); err != nil {
		t.Fatal(err)
	}
	if err := store.Record(context.Background(), plan.ID, StateUncertain, json.RawMessage(`{"requestId":"r-1"}`)); err != nil {
		t.Fatalf("Record(uncertain) error = %v", err)
	}
	if err := store.Record(context.Background(), plan.ID, StateReconciled, json.RawMessage(`{"observed":"applied"}`)); err != nil {
		t.Fatalf("Record(reconciled) error = %v", err)
	}
	got, err := store.Get(context.Background(), plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != StateReconciled || string(got.Result) != `{"observed":"applied"}` {
		t.Errorf("Get() after reconciliation = state %q result %s", got.State, got.Result)
	}
	if err := store.Record(context.Background(), plan.ID, StateSucceeded, json.RawMessage(`{}`)); !errors.Is(err, ErrConflict) {
		t.Errorf("Record() after reconciliation error = %v, want ErrConflict", err)
	}
}

func TestProgressPersistsBatchResultOnlyDuringDispatchAndSubmittedIsRepeatable(t *testing.T) {
	store := openTestStore(t, filepath.Join(t.TempDir(), "approvals.sqlite"))
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := store.Prepare(context.Background(), "scope-a", json.RawMessage(`{"operation":"tag"}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Progress(context.Background(), plan.ID, json.RawMessage(`{"step":1}`)); !errors.Is(err, ErrConflict) {
		t.Fatalf("Progress() before claim error = %v, want ErrConflict", err)
	}
	signature, err := Sign(plan, privateKey)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Claim(context.Background(), plan.ID, "scope-a", signature, publicKey); err != nil {
		t.Fatal(err)
	}
	if err := store.Progress(context.Background(), plan.ID, json.RawMessage(`{"step":1,"requestId":"r-1"}`)); err != nil {
		t.Fatalf("Progress() during dispatch error = %v", err)
	}
	if err := store.Record(context.Background(), plan.ID, StateSubmitted, json.RawMessage(`{"workRequestId":"wr-1"}`)); err != nil {
		t.Fatalf("Record(submitted) error = %v", err)
	}
	if err := store.Record(context.Background(), plan.ID, StateSubmitted, json.RawMessage(`{"workRequestId":"wr-1","step":2}`)); err != nil {
		t.Fatalf("Record(submitted) update error = %v", err)
	}
	if err := store.Record(context.Background(), plan.ID, StateSucceeded, json.RawMessage(`{"state":"done"}`)); err != nil {
		t.Fatalf("Record(succeeded) error = %v", err)
	}
	if err := store.Progress(context.Background(), plan.ID, json.RawMessage(`{}`)); !errors.Is(err, ErrConflict) {
		t.Errorf("Progress() after dispatch error = %v, want ErrConflict", err)
	}
	got, err := store.Get(context.Background(), plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != StateSucceeded || string(got.Result) != `{"state":"done"}` {
		t.Errorf("final plan = state %q, result %s", got.State, got.Result)
	}
}

func TestClaimIsAtomicAcrossConcurrentStoreHandles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "approvals.sqlite")
	first := openTestStore(t, path)
	second := openTestStore(t, path)
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := first.Prepare(context.Background(), "scope-a", json.RawMessage(`{"operation":"tag"}`))
	if err != nil {
		t.Fatal(err)
	}
	signature, err := Sign(plan, privateKey)
	if err != nil {
		t.Fatal(err)
	}

	const attempts = 24
	var successes int
	var successMu sync.Mutex
	var wg sync.WaitGroup
	for i := 0; i < attempts; i++ {
		store := first
		if i%2 == 1 {
			store = second
		}
		wg.Add(1)
		go func(store *Store) {
			defer wg.Done()
			_, err := store.Claim(context.Background(), plan.ID, "scope-a", signature, publicKey)
			if err == nil {
				successMu.Lock()
				successes++
				successMu.Unlock()
			} else if !errors.Is(err, ErrConflict) {
				t.Errorf("concurrent Claim() error = %v, want ErrConflict or success", err)
			}
		}(store)
	}
	wg.Wait()
	if successes != 1 {
		t.Errorf("successful claims = %d, want exactly one", successes)
	}
}

func TestOpenUsesPrivateDatabasePermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "approvals.sqlite")
	_ = openTestStore(t, path)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm() & 0o077; got != 0 {
		t.Errorf("database permissions = %04o, want no group/world access", info.Mode().Perm())
	}
}

func TestPlanJSONUsesCamelCaseFields(t *testing.T) {
	plan := Plan{
		ID:        "id",
		Digest:    "digest",
		Binding:   "scope",
		State:     StatePrepared,
		Preview:   json.RawMessage(`{}`),
		Result:    json.RawMessage(`null`),
		ExpiresAt: time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC),
	}
	encoded, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &fields); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"id", "digest", "binding", "state", "preview", "result", "expiresAt"} {
		if _, ok := fields[field]; !ok {
			t.Errorf("Plan JSON lacks camelCase field %q: %s", field, encoded)
		}
	}
}

func TestPrepareRejectsEmptyBindingAndInvalidJSON(t *testing.T) {
	store := openTestStore(t, filepath.Join(t.TempDir(), "approvals.sqlite"))
	if _, err := store.Prepare(context.Background(), "", json.RawMessage(`{}`)); err == nil {
		t.Error("Prepare() accepted an empty binding")
	}
	if _, err := store.Prepare(context.Background(), "scope-a", json.RawMessage(`{"bad":`)); err == nil {
		t.Error("Prepare() accepted invalid JSON")
	}
}

func TestGetSurvivesRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "approvals.sqlite")
	store := openTestStore(t, path)
	plan, err := store.Prepare(context.Background(), "scope-a", json.RawMessage(`{"operation":"tag"}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("Open() after restart: %v", err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	got, err := reopened.Get(context.Background(), plan.ID)
	if err != nil {
		t.Fatalf("Get() after restart: %v", err)
	}
	if got.ID != plan.ID || got.Digest != plan.Digest || string(got.Preview) != string(plan.Preview) || got.State != StatePrepared {
		t.Errorf("Get() after restart = %#v, want prepared plan %#v", got, plan)
	}
}

func openTestStore(t *testing.T, path string) *Store {
	t.Helper()
	store, err := Open(path)
	if err != nil {
		t.Fatalf("Open(%q): %v", path, err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}
