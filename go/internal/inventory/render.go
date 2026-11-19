package inventory

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// RenderJSON serializes a catalog with stable field and operation ordering.
func RenderJSON(catalog Catalog) ([]byte, error) {
	operations := append([]Operation(nil), catalog.Operations...)
	sortOperations(operations)
	catalog.Operations = operations
	var output bytes.Buffer
	encoder := json.NewEncoder(&output)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(catalog); err != nil {
		return nil, fmt.Errorf("encode OCI coverage catalog: %w", err)
	}
	return output.Bytes(), nil
}

// RenderMarkdown produces a service summary and a full searchable operation
// table from the same catalog used for the machine-readable JSON artifact.
func RenderMarkdown(catalog Catalog) []byte {
	operations := append([]Operation(nil), catalog.Operations...)
	sortOperations(operations)
	areas := make(map[string]areaCounts)
	functionalAreas := make(map[string]functionalAreaCounts)
	for _, operation := range operations {
		counts := areas[operation.Area]
		counts.total++
		switch operation.Class {
		case ClassRead:
			counts.read++
		case ClassWrite:
			counts.write++
		default:
			counts.unknown++
		}
		switch operation.Status {
		case StatusSupported:
			counts.supported++
		case StatusExcluded:
			counts.excluded++
		default:
			counts.deferred++
		}
		areas[operation.Area] = counts

		functionalArea := operation.FunctionalArea
		if functionalArea == "" {
			functionalArea = "unclassified"
		}
		grouped := functionalAreas[functionalArea]
		if grouped.groups == nil {
			grouped.groups = make(map[string]struct{})
		}
		grouped.groups[operation.Package+"."+operation.Client] = struct{}{}
		grouped.counts.total++
		switch operation.Class {
		case ClassRead:
			grouped.counts.read++
		case ClassWrite:
			grouped.counts.write++
		default:
			grouped.counts.unknown++
		}
		switch operation.Status {
		case StatusSupported:
			grouped.counts.supported++
		case StatusExcluded:
			grouped.counts.excluded++
		default:
			grouped.counts.deferred++
		}
		functionalAreas[functionalArea] = grouped
	}

	var output strings.Builder
	output.WriteString("# OCI Go SDK coverage\n\n")
	fmt.Fprintf(&output, "SDK version: `%s`\n\n", markdownCell(catalog.SDKVersion))
	output.WriteString("Regenerate and check these files from the Go module root with `go run ./cmd/oci-inventory`; the command reads `internal/server/supported.txt`.\n\n")
	fmt.Fprintf(&output, "Total operations: **%d**\n\n", len(operations))
	output.WriteString("## Service matrix\n\n")
	output.WriteString("| Area | Operations | Read | Write | Unknown | Supported | Deferred | Excluded |\n")
	output.WriteString("| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |\n")
	areaNames := make([]string, 0, len(areas))
	for area := range areas {
		areaNames = append(areaNames, area)
	}
	sort.Strings(areaNames)
	for _, area := range areaNames {
		counts := areas[area]
		fmt.Fprintf(&output, "| %s | %d | %d | %d | %d | %d | %d | %d |\n",
			markdownCell(area), counts.total, counts.read, counts.write, counts.unknown,
			counts.supported, counts.deferred, counts.excluded)
	}
	output.WriteString("\n## Functional area matrix\n\n")
	output.WriteString("| Functional area | SDK package/client pairs | Operations | Read | Write | Unknown | Supported | Deferred | Excluded |\n")
	output.WriteString("| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |\n")
	functionalAreaNames := make([]string, 0, len(functionalAreas))
	for functionalArea := range functionalAreas {
		functionalAreaNames = append(functionalAreaNames, functionalArea)
	}
	sort.Strings(functionalAreaNames)
	for _, functionalArea := range functionalAreaNames {
		grouped := functionalAreas[functionalArea]
		counts := grouped.counts
		fmt.Fprintf(&output, "| %s | %d | %d | %d | %d | %d | %d | %d | %d |\n",
			markdownCell(functionalArea), len(grouped.groups), counts.total, counts.read, counts.write,
			counts.unknown, counts.supported, counts.deferred, counts.excluded)
	}
	output.WriteString("\n## Catalog details\n\n")
	output.WriteString("Functional areas use an explicit map for all 174 SDK packages, with client-specific overrides where one package spans domains. Summary counts are distinct package/client pairs.\n\n")
	output.WriteString("The complete searchable catalog is in `oci-coverage.json`, including each operation's source evidence, class evidence, and status reason. Class defaults from the literal SDK HTTP verb: `GET` and `HEAD` are read; `POST`, `PUT`, `PATCH`, and `DELETE` are write; other or missing verbs are unknown. Three reviewed POST query operations are classified read, with operation-specific evidence in `class_evidence`. Area and path come from SDK source literals.\n\n")
	output.WriteString("Search the full catalog in `oci-coverage.json` with `jq '.operations[] | select(.id == \"core.ComputeClient.ListInstances\")'`.\n")
	return []byte(output.String())
}

// WriteArtifacts writes the generated catalog files or returns an error when
// check mode finds missing or stale output.
func WriteArtifacts(directory string, jsonData, markdownData []byte, check bool) error {
	artifacts := []struct {
		name string
		data []byte
	}{
		{name: "oci-coverage.json", data: jsonData},
		{name: "oci-coverage.md", data: markdownData},
	}
	if check {
		var stale []string
		for _, artifact := range artifacts {
			path := filepath.Join(directory, artifact.name)
			current, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(current, artifact.data) {
				stale = append(stale, artifact.name)
			}
		}
		if len(stale) > 0 {
			return fmt.Errorf("coverage artifacts are missing or stale: %s", strings.Join(stale, ", "))
		}
		return nil
	}
	if err := os.MkdirAll(directory, 0o755); err != nil {
		return fmt.Errorf("create coverage output directory: %w", err)
	}
	for _, artifact := range artifacts {
		if err := writeAtomic(filepath.Join(directory, artifact.name), artifact.data); err != nil {
			return fmt.Errorf("write %s: %w", artifact.name, err)
		}
	}
	return nil
}

type areaCounts struct {
	total     int
	read      int
	write     int
	unknown   int
	supported int
	deferred  int
	excluded  int
}

type functionalAreaCounts struct {
	counts areaCounts
	groups map[string]struct{}
}

func markdownCell(value string) string {
	value = strings.ReplaceAll(value, "|", "\\|")
	value = strings.ReplaceAll(value, "\r\n", "<br>")
	value = strings.ReplaceAll(value, "\n", "<br>")
	value = strings.ReplaceAll(value, "\r", "<br>")
	return value
}

func writeAtomic(path string, data []byte) error {
	directory := filepath.Dir(path)
	temporary, err := os.CreateTemp(directory, ".oci-coverage-*")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if _, err := temporary.Write(data); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	if err := os.Rename(temporaryPath, path); err != nil {
		return err
	}
	return nil
}
