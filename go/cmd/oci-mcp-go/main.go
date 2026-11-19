package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sarthak-pansare/oci-mcp-server/go/internal/approval"
	"github.com/sarthak-pansare/oci-mcp-server/go/internal/server"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "oci-mcp-go:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	switch {
	case len(args) == 0:
		s, closeStore, err := server.Open(os.Getenv("OCI_MCP_CONFIG"))
		if err != nil {
			return err
		}
		defer closeStore()
		return s.Run(context.Background(), &mcp.StdioTransport{})
	case len(args) == 1 && args[0] == "catalog":
		for _, id := range server.CatalogIDs() {
			fmt.Println(id)
		}
		return nil
	case len(args) == 2 && args[0] == "keygen":
		return generateKey(args[1])
	case len(args) == 3 && args[0] == "sign":
		return sign(args[1], args[2])
	default:
		return errors.New("usage: oci-mcp-go [catalog | keygen PRIVATE_KEY_FILE | sign PLAN_FILE PRIVATE_KEY_FILE]")
	}
}

func generateKey(path string) error {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, writeErr := fmt.Fprintln(f, base64.StdEncoding.EncodeToString(private))
	if err := errors.Join(writeErr, f.Close()); err != nil {
		_ = os.Remove(path)
		return err
	}
	fmt.Println(base64.StdEncoding.EncodeToString(public))
	return nil
}

func sign(planPath, keyPath string) error {
	planFile, err := os.Open(planPath)
	if err != nil {
		return err
	}
	defer planFile.Close()
	data, err := io.ReadAll(io.LimitReader(planFile, (64<<10)+1))
	if err != nil || len(data) > 64<<10 {
		return errors.New("cannot read plan file or it exceeds 64 KiB")
	}
	var plan approval.Plan
	if err := json.Unmarshal(data, &plan); err != nil {
		return errors.New("plan file must contain the JSON returned by prepare")
	}
	var preview bytes.Buffer
	if err := json.Indent(&preview, plan.Preview, "", "  "); err != nil {
		return errors.New("plan preview is invalid")
	}
	terminal, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return errors.New("sign must run from a trusted operator terminal")
	}
	defer terminal.Close()
	if _, err := fmt.Fprintf(terminal, "OCI change %s\nValid until %s\n%s\n\nDigest: %s\nType the full digest to approve: ", plan.ID, plan.ExpiresAt.UTC(), preview.String(), plan.Digest); err != nil {
		return err
	}
	line, err := bufio.NewReader(io.LimitReader(terminal, 256)).ReadString('\n')
	if err != nil || strings.TrimSpace(line) != plan.Digest {
		return errors.New("change was not approved")
	}
	f, err := os.Open(keyPath)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return errors.New("approval key must be a private regular file with owner-only permissions")
	}
	raw, err := io.ReadAll(io.LimitReader(f, 256))
	if err != nil {
		return err
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(key) != ed25519.PrivateKeySize {
		return errors.New("approval key must encode a 64-byte Ed25519 private key")
	}
	signature, err := approval.Sign(plan, ed25519.PrivateKey(key))
	if err != nil {
		return err
	}
	fmt.Println(signature)
	return nil
}
