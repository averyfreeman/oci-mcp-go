package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func captureStdout(t *testing.T, run func() error) (string, error) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	defer func() { os.Stdout = old }()
	runErr := run()
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	output, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	return string(output), runErr
}

func TestGenerateKeyWritesPrivateKeyAndMatchingPublicKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "approval.key")
	output, err := captureStdout(t, func() error { return generateKey(path) })
	if err != nil {
		t.Fatal(err)
	}
	publicKey, err := base64.StdEncoding.DecodeString(strings.TrimSpace(output))
	if err != nil || len(publicKey) != ed25519.PublicKeySize {
		t.Fatalf("public key output is invalid: %v", err)
	}
	privateData, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	privateKey, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(privateData)))
	if err != nil || len(privateKey) != ed25519.PrivateKeySize {
		t.Fatalf("private key file is invalid: %v", err)
	}
	if !bytes.Equal(ed25519.PrivateKey(privateKey).Public().(ed25519.PublicKey), publicKey) {
		t.Fatal("generated public key does not match private key")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("approval private key mode = %o, want 600", info.Mode().Perm())
	}
}

func TestGenerateKeyDoesNotOverwriteExistingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "approval.key")
	sentinel := []byte("keep-this-existing-file")
	if err := os.WriteFile(path, sentinel, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := captureStdout(t, func() error { return generateKey(path) }); err == nil {
		t.Fatal("keygen overwrote an existing file")
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, sentinel) {
		t.Fatal("existing file contents changed")
	}
}

func TestSignFailsClosedWithoutTrustedTerminal(t *testing.T) {
	terminal, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err == nil {
		_ = terminal.Close()
		t.Skip("test process has a controlling terminal")
	}
	dir := t.TempDir()
	planPath := filepath.Join(dir, "plan.json")
	if err := os.WriteFile(planPath, []byte(`{"id":"plan","digest":"digest","preview":{"operation":"test"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	err = sign(planPath, filepath.Join(dir, "approval.key"))
	if err == nil || !strings.Contains(err.Error(), "trusted operator terminal") {
		t.Fatalf("sign without terminal error = %v", err)
	}
}
