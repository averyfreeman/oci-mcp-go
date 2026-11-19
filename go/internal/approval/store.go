// Package approval stores signed, expiring plans and atomically claims them for
// dispatch.
package approval

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const (
	// StatePrepared is the state of a plan before an approval claims it.
	StatePrepared = "prepared"
	// StateDispatching means an approval has been claimed for a single dispatch.
	StateDispatching = "dispatching"
	// StateUncertain marks a dispatch whose outcome needs reconciliation.
	StateUncertain = "uncertain"
	// StateSubmitted is an OCI work request submitted for asynchronous completion.
	StateSubmitted = "submitted"
	// StateReconciling marks a plan being checked after an uncertain dispatch.
	StateReconciling = "reconciling"
	// StateReconciled marks a plan whose uncertain outcome was reconciled.
	StateReconciled = "reconciled"
	// StateSucceeded is a common successful outcome state for Record.
	StateSucceeded = "succeeded"
	// StatePartial means an async step succeeded and later steps were left unexecuted.
	StatePartial = "partial"
	// StateApplied is a common successful outcome state for Record.
	StateApplied = "applied"
	// StateFailed is a common unsuccessful outcome state for Record.
	StateFailed = "failed"
)

const (
	planTTL       = 5 * time.Minute
	sqliteTimeout = 10 * time.Second
)

var (
	// ErrNotFound means that the requested plan does not exist.
	ErrNotFound = errors.New("approval plan not found")
	// ErrConflict means that the plan is no longer in a state that permits the operation.
	ErrConflict = errors.New("approval plan state conflict")
	// ErrExpired means that the plan's approval window has elapsed.
	ErrExpired = errors.New("approval plan expired")
	// ErrInvalidSignature means that the signature is malformed or invalid.
	ErrInvalidSignature = errors.New("invalid approval signature")
	// ErrBindingMismatch means that the supplied scope does not match the plan.
	ErrBindingMismatch = errors.New("approval binding mismatch")
	// ErrInvalidBinding means that a binding is empty.
	ErrInvalidBinding = errors.New("approval binding is empty")
	// ErrInvalidPreview means that preview JSON is malformed or ambiguous.
	ErrInvalidPreview = errors.New("invalid preview JSON")
	// ErrInvalidResult means that result JSON is malformed.
	ErrInvalidResult = errors.New("invalid result JSON")
	// ErrInvalidState means that the requested state transition is invalid.
	ErrInvalidState = errors.New("invalid approval state")
	// ErrInvalidKey means that an Ed25519 key has the wrong size.
	ErrInvalidKey = errors.New("invalid Ed25519 key")
	// ErrPlanIntegrity means that the stored or supplied plan fields do not match its digest.
	ErrPlanIntegrity = errors.New("approval plan digest mismatch")
)

// Plan is a prepared operation and its durable approval state.
type Plan struct {
	ID        string          `json:"id"`
	Digest    string          `json:"digest"`
	Binding   string          `json:"binding"`
	State     string          `json:"state"`
	Preview   json.RawMessage `json:"preview"`
	Result    json.RawMessage `json:"result,omitempty"`
	ExpiresAt time.Time       `json:"expiresAt"`
}

// Store is a durable SQLite-backed approval plan store.
type Store struct {
	db *sql.DB
}

// Open opens or creates a private SQLite approval database at path.
func Open(path string) (*Store, error) {
	if strings.TrimSpace(path) == "" {
		return nil, fmt.Errorf("open approval store: path is empty")
	}

	dsn := path
	databasePath := path
	if path != ":memory:" {
		absolutePath, err := filepath.Abs(path)
		if err != nil {
			return nil, fmt.Errorf("resolve approval database path: %w", err)
		}
		file, err := os.OpenFile(absolutePath, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			return nil, fmt.Errorf("create approval database: %w", err)
		}
		if err := file.Chmod(0o600); err != nil {
			_ = file.Close()
			return nil, fmt.Errorf("set approval database permissions: %w", err)
		}
		if err := file.Close(); err != nil {
			return nil, fmt.Errorf("close approval database file: %w", err)
		}
		databasePath = absolutePath

		dsnURL := url.URL{Scheme: "file", Path: absolutePath}
		query := url.Values{}
		query.Set("_pragma", fmt.Sprintf("busy_timeout(%d)", sqliteTimeout.Milliseconds()))
		dsnURL.RawQuery = query.Encode()
		dsn = dsnURL.String()
	}

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open approval database: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	store := &Store{db: db}
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("connect to approval database: %w", err)
	}
	if _, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS plans (
			id TEXT PRIMARY KEY NOT NULL,
			digest TEXT NOT NULL,
			binding TEXT NOT NULL,
			state TEXT NOT NULL,
			preview BLOB NOT NULL,
			result BLOB,
			expires_at INTEGER NOT NULL
		)`); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("initialize approval database: %w", err)
	}
	if path != ":memory:" {
		if err := os.Chmod(filepath.Clean(databasePath), 0o600); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("secure approval database: %w", err)
		}
	}
	return store, nil
}

// Close closes the underlying SQLite database.
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// Prepare validates and stores a canonical preview with a unique ID and expiry.
func (s *Store) Prepare(ctx context.Context, binding string, preview json.RawMessage) (Plan, error) {
	if strings.TrimSpace(binding) == "" {
		return Plan{}, ErrInvalidBinding
	}
	canonicalPreview, err := canonicalJSON(preview)
	if err != nil {
		return Plan{}, fmt.Errorf("%w: %v", ErrInvalidPreview, err)
	}
	id, err := newID()
	if err != nil {
		return Plan{}, fmt.Errorf("generate approval plan ID: %w", err)
	}
	expiresAt := time.Now().UTC().Add(planTTL)
	plan := Plan{
		ID:        id,
		Binding:   binding,
		State:     StatePrepared,
		Preview:   canonicalPreview,
		ExpiresAt: expiresAt,
	}
	plan.Digest = planDigest(plan)
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO plans (id, digest, binding, state, preview, expires_at)
		VALUES (?, ?, ?, ?, ?, ?)`,
		plan.ID, plan.Digest, plan.Binding, plan.State, []byte(plan.Preview), plan.ExpiresAt.UnixNano()); err != nil {
		return Plan{}, fmt.Errorf("save approval plan: %w", err)
	}
	return plan, nil
}

// Get returns a stored plan, including its latest dispatch result.
func (s *Store) Get(ctx context.Context, id string) (Plan, error) {
	return s.get(ctx, id)
}

// Claim verifies an approval signature and atomically transitions a prepared
// plan to dispatching. A plan can be claimed only once.
func (s *Store) Claim(ctx context.Context, id, binding, signature string, publicKey ed25519.PublicKey) (Plan, error) {
	if len(publicKey) != ed25519.PublicKeySize {
		return Plan{}, ErrInvalidKey
	}
	plan, err := s.get(ctx, id)
	if err != nil {
		return Plan{}, err
	}
	if plan.State != StatePrepared {
		return Plan{}, ErrConflict
	}
	if !plan.ExpiresAt.After(time.Now()) {
		return Plan{}, ErrExpired
	}
	if binding != plan.Binding {
		return Plan{}, ErrBindingMismatch
	}
	if !planMatchesDigest(plan) {
		return Plan{}, ErrPlanIntegrity
	}
	signatureBytes, err := base64.RawURLEncoding.DecodeString(signature)
	if err != nil || !ed25519.Verify(publicKey, digestBytes(plan.Digest), signatureBytes) {
		return Plan{}, ErrInvalidSignature
	}

	now := time.Now().UTC().UnixNano()
	result, err := s.db.ExecContext(ctx, `
		UPDATE plans
		SET state = ?
		WHERE id = ? AND state = ? AND binding = ? AND digest = ? AND expires_at = ? AND expires_at > ?`,
		StateDispatching, plan.ID, StatePrepared, binding, plan.Digest, plan.ExpiresAt.UnixNano(), now)
	if err != nil {
		return Plan{}, fmt.Errorf("claim approval plan: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return Plan{}, fmt.Errorf("check approval claim: %w", err)
	}
	if rows != 1 {
		current, err := s.get(ctx, id)
		if err != nil {
			return Plan{}, err
		}
		if !current.ExpiresAt.After(time.Now()) {
			return Plan{}, ErrExpired
		}
		if current.State != StatePrepared {
			return Plan{}, ErrConflict
		}
		if current.Binding != binding {
			return Plan{}, ErrBindingMismatch
		}
		return Plan{}, ErrPlanIntegrity
	}
	plan.State = StateDispatching
	return plan, nil
}

// Record stores a dispatch or reconciliation result. A first record is allowed
// from dispatching; later reconciliation records are allowed from uncertain or
// reconciling. Terminal states cannot be recorded again.
func (s *Store) Record(ctx context.Context, id, state string, result json.RawMessage) error {
	if !validRecordState(state) {
		return ErrInvalidState
	}
	if result != nil && !json.Valid(result) {
		return ErrInvalidResult
	}
	var resultValue any
	if result != nil {
		resultValue = []byte(result)
	}
	update, err := s.db.ExecContext(ctx, `
		UPDATE plans
		SET state = ?, result = ?
		WHERE id = ? AND state IN (?, ?, ?, ?)`,
		state, resultValue, id, StateDispatching, StateSubmitted, StateUncertain, StateReconciling)
	if err != nil {
		return fmt.Errorf("record approval result: %w", err)
	}
	rows, err := update.RowsAffected()
	if err != nil {
		return fmt.Errorf("check approval result: %w", err)
	}
	if rows == 1 {
		return nil
	}
	if _, err := s.get(ctx, id); err != nil {
		return err
	}
	return ErrConflict
}

// Progress replaces the stored result while a claimed plan is still
// dispatching. It is intended for journaling batch-step request IDs and
// intermediate results without changing the dispatch state.
func (s *Store) Progress(ctx context.Context, id string, result json.RawMessage) error {
	if result != nil && !json.Valid(result) {
		return ErrInvalidResult
	}
	var resultValue any
	if result != nil {
		resultValue = []byte(result)
	}
	update, err := s.db.ExecContext(ctx, `
		UPDATE plans
		SET result = ?
		WHERE id = ? AND state = ?`,
		resultValue, id, StateDispatching)
	if err != nil {
		return fmt.Errorf("record approval progress: %w", err)
	}
	rows, err := update.RowsAffected()
	if err != nil {
		return fmt.Errorf("check approval progress: %w", err)
	}
	if rows == 1 {
		return nil
	}
	if _, err := s.get(ctx, id); err != nil {
		return err
	}
	return ErrConflict
}

// Sign signs a prepared plan's digest with an Ed25519 private key. The
// signature is encoded as unpadded URL-safe base64 for transport.
func Sign(plan Plan, privateKey ed25519.PrivateKey) (string, error) {
	if len(privateKey) != ed25519.PrivateKeySize {
		return "", ErrInvalidKey
	}
	if plan.State != StatePrepared || !planMatchesDigest(plan) {
		return "", ErrPlanIntegrity
	}
	signature := ed25519.Sign(privateKey, digestBytes(plan.Digest))
	return base64.RawURLEncoding.EncodeToString(signature), nil
}

func (s *Store) get(ctx context.Context, id string) (Plan, error) {
	var plan Plan
	var preview []byte
	var result []byte
	var expiresAt int64
	err := s.db.QueryRowContext(ctx, `
		SELECT id, digest, binding, state, preview, result, expires_at
		FROM plans WHERE id = ?`, id).Scan(
		&plan.ID, &plan.Digest, &plan.Binding, &plan.State, &preview, &result, &expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Plan{}, ErrNotFound
	}
	if err != nil {
		return Plan{}, fmt.Errorf("load approval plan: %w", err)
	}
	plan.Preview = append(json.RawMessage(nil), preview...)
	plan.Result = append(json.RawMessage(nil), result...)
	plan.ExpiresAt = time.Unix(0, expiresAt).UTC()
	return plan, nil
}

func newID() (string, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(id[:]), nil
}

func planDigest(plan Plan) string {
	hash := sha256.New()
	_, _ = hash.Write([]byte("oci-mcp-approval-plan-v1\x00"))
	writeDigestPart(hash.Write, []byte(plan.ID))
	writeDigestPart(hash.Write, []byte(plan.Binding))
	var expiry [8]byte
	binary.BigEndian.PutUint64(expiry[:], uint64(plan.ExpiresAt.UnixNano()))
	writeDigestPart(hash.Write, expiry[:])
	writeDigestPart(hash.Write, plan.Preview)
	return hex.EncodeToString(hash.Sum(nil))
}

func writeDigestPart(write func([]byte) (int, error), data []byte) {
	var size [8]byte
	binary.BigEndian.PutUint64(size[:], uint64(len(data)))
	_, _ = write(size[:])
	_, _ = write(data)
}

func digestBytes(digest string) []byte {
	decoded, err := hex.DecodeString(digest)
	if err != nil {
		return nil
	}
	return decoded
}

func planMatchesDigest(plan Plan) bool {
	canonicalPreview, err := canonicalJSON(plan.Preview)
	if err != nil {
		return false
	}
	plan.Preview = canonicalPreview
	return plan.Digest == planDigest(plan)
}

func validRecordState(state string) bool {
	if strings.TrimSpace(state) == "" || state == StatePrepared || state == StateDispatching {
		return false
	}
	switch state {
	case StateSubmitted, StateSucceeded, StatePartial, StateFailed, StateUncertain,
		StateReconciling, StateReconciled, StateApplied:
		return true
	default:
		return false
	}
}
