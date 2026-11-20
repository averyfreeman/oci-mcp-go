package server

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestSDKCoverageMatchesRegisteredAdapters(t *testing.T) {
	raw, err := os.ReadFile("supported.txt")
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Fields(string(raw))
	got := CatalogIDs()
	got = slices.DeleteFunc(got, func(id string) bool { return id == "oci.Scope.Current" })
	if !slices.Equal(got, want) {
		t.Fatalf("SDK list does not match OCI adapters\nregistered: %v\ninventory:  %v", got, want)
	}
}

func TestEverySupportedAdapterIsDiscoverableAndRunnable(t *testing.T) {
	r := NewRegistry("tenancy", "region", []string{"allowed"})
	registerReadClients(r, ociClients{}, nil)
	registerWriteClients(r, ociClients{})
	r.hideWrites = false

	raw, err := os.ReadFile("supported.txt")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range strings.Fields(string(raw)) {
		op, ok := r.operations[id]
		if !ok {
			t.Errorf("supported operation %s has no registered adapter", id)
			continue
		}
		if op.Schema == nil || op.validate == nil {
			t.Errorf("supported operation %s has no input schema or validator", id)
		}
		if op.Class == "read" && op.run == nil {
			t.Errorf("read operation %s has no run handler", id)
		}
		if op.Class == "write" && (op.prepare == nil || op.apply == nil) {
			t.Errorf("write operation %s lacks a prepare/apply handler", id)
		}
		found, err := r.search(searchInput{ID: id})
		if err != nil || len(found.Operations) != 1 || found.Operations[0].ID != id || found.Operations[0].Schema == nil {
			t.Errorf("supported operation %s is not discoverable with its schema: %+v, %v", id, found, err)
		}
	}
}

func TestEverySupportedOperationAcceptsSchemaGeneratedArguments(t *testing.T) {
	r := NewRegistry("tenancy", "region", []string{"allowed"})
	registerReadClients(r, ociClients{}, nil)
	registerWriteClients(r, ociClients{})
	raw, err := os.ReadFile("supported.txt")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range strings.Fields(string(raw)) {
		op := r.operations[id]
		encoded, err := json.Marshal(op.Schema)
		if err != nil {
			t.Fatalf("%s schema marshal: %v", id, err)
		}
		var schema map[string]any
		if err := json.Unmarshal(encoded, &schema); err != nil {
			t.Fatalf("%s schema decode: %v", id, err)
		}
		args := schemaArguments(schema)
		if err := op.validate(args); err != nil {
			t.Errorf("%s rejected representative arguments %#v: %v", id, args, err)
		}
	}
}

func schemaArguments(schema map[string]any) map[string]any {
	args := map[string]any{}
	properties, _ := schema["properties"].(map[string]any)
	required, _ := schema["required"].([]any)
	for _, rawName := range required {
		name, ok := rawName.(string)
		if !ok {
			continue
		}
		property, _ := properties[name].(map[string]any)
		args[name] = schemaValue(name, property)
	}
	return args
}

func schemaValue(name string, schema map[string]any) any {
	if value, ok := schema["const"]; ok {
		return value
	}
	if values, ok := schema["enum"].([]any); ok && len(values) > 0 {
		return values[0]
	}
	typ, _ := schema["type"].(string)
	if values, ok := schema["type"].([]any); ok {
		for _, value := range values {
			if candidate, ok := value.(string); ok && candidate != "null" {
				typ = candidate
				break
			}
		}
	}
	switch typ {
	case "object":
		return schemaArguments(schema)
	case "array":
		items, _ := schema["items"].(map[string]any)
		return []any{schemaValue(name, items)}
	case "integer", "number":
		return float64(1)
	case "boolean":
		return false
	case "string":
		lower := strings.ToLower(name)
		switch {
		case strings.Contains(lower, "compartment"):
			return "allowed"
		case strings.Contains(lower, "namespace"):
			return "oci_computeagent"
		case strings.Contains(lower, "start"):
			return "2026-11-19T00:00:00Z"
		case strings.Contains(lower, "end"):
			return "2026-11-19T00:01:00Z"
		case strings.Contains(lower, "query"):
			return "CpuUtilization[1m].mean()"
		default:
			return "test"
		}
	default:
		return nil
	}
}
