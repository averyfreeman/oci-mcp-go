// Command oci-inventory generates a deterministic operation inventory for the
// pinned Oracle OCI Go SDK and checks it for drift.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"github.com/sarthak-pansare/oci-mcp-server/go/internal/inventory"
)

const (
	ociSDKModule  = "github.com/oracle/oci-go-sdk/v65"
	ociSDKVersion = "v65.131.0"
)

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		fmt.Fprintf(os.Stderr, "oci-inventory: %v\n", err)
		os.Exit(2)
	}
}

func run(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("oci-inventory", flag.ContinueOnError)
	flags.SetOutput(stderr)
	sdkRoot := flags.String("sdk-root", "", "OCI SDK source root (default: resolve the pinned module from go.mod)")
	supportedFile := flags.String("supported-file", "internal/server/supported.txt", "newline-delimited supported operation IDs")
	outputDir := flags.String("out-dir", "../docs", "directory for generated coverage artifacts")
	check := flags.Bool("check", false, "fail if generated coverage artifacts are missing or stale")
	var supportedFlags stringList
	flags.Var(&supportedFlags, "supported", "supported package.Client.Method ID (repeatable)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(flags.Args(), " "))
	}

	root := *sdkRoot
	version := ociSDKVersion
	if root == "" {
		resolvedVersion, resolvedRoot, err := resolveSDKModule()
		if err != nil {
			return err
		}
		if resolvedVersion != ociSDKVersion {
			return fmt.Errorf("OCI SDK version is %s; inventory is pinned to %s", resolvedVersion, ociSDKVersion)
		}
		root = resolvedRoot
		version = resolvedVersion
	}

	supported, err := inventory.ReadSupported(*supportedFile, supportedFlags)
	if err != nil {
		return err
	}
	catalog, err := inventory.Build(root, version, supported)
	if err != nil {
		return err
	}
	jsonData, err := inventory.RenderJSON(catalog)
	if err != nil {
		return err
	}
	markdownData := inventory.RenderMarkdown(catalog)
	if err := inventory.WriteArtifacts(*outputDir, jsonData, markdownData, *check); err != nil {
		return err
	}
	verb := "wrote"
	if *check {
		verb = "checked"
	}
	_, err = fmt.Fprintf(stdout, "%s %d OCI SDK operations from %s\n", verb, len(catalog.Operations), version)
	return err
}

func resolveSDKModule() (version, root string, err error) {
	command := exec.Command("go", "list", "-m", "-f", "{{.Version}}\t{{.Dir}}", ociSDKModule)
	output, err := command.Output()
	if err != nil {
		return "", "", fmt.Errorf("resolve %s from go.mod: %w", ociSDKModule, err)
	}
	fields := strings.Split(strings.TrimSpace(string(output)), "\t")
	if len(fields) != 2 || fields[0] == "" || fields[1] == "" {
		return "", "", fmt.Errorf("go list returned invalid OCI SDK module information %q", strings.TrimSpace(string(output)))
	}
	return fields[0], fields[1], nil
}

type stringList []string

func (values *stringList) String() string {
	return strings.Join(*values, ",")
}

func (values *stringList) Set(value string) error {
	*values = append(*values, value)
	return nil
}
