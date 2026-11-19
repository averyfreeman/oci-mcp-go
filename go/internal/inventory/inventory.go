// Package inventory scans the pinned OCI Go SDK source and records the
// operation surface exposed by generated service clients.
package inventory

import (
	"fmt"
	"sort"
)

const (
	StatusSupported = "supported"
	StatusDeferred  = "deferred"
	StatusExcluded  = "excluded"

	ClassRead    = "read"
	ClassWrite   = "write"
	ClassUnknown = "unknown"
)

// Operation describes one exported SDK client method that accepts a typed
// request. Source-derived fields stay empty or unknown when the SDK source does
// not expose the corresponding metadata as literals.
type Operation struct {
	ID             string `json:"id"`
	Package        string `json:"package"`
	Client         string `json:"client"`
	Method         string `json:"method"`
	FunctionalArea string `json:"functional_area"`
	Area           string `json:"area"`
	Class          string `json:"class"`
	ClassEvidence  string `json:"class_evidence"`
	HTTPMethod     string `json:"http_method,omitempty"`
	Path           string `json:"path,omitempty"`
	Evidence       string `json:"evidence"`
	Status         string `json:"status"`
	Reason         string `json:"reason"`
}

// Catalog is the versioned, deterministic inventory document.
type Catalog struct {
	SDKVersion string      `json:"sdk_version"`
	Operations []Operation `json:"operations"`
}

// Build scans the SDK source and applies the supported registry and the small,
// explicit exclusion policy.
func Build(sdkRoot, sdkVersion string, supportedIDs []string) (Catalog, error) {
	operations, err := Scan(sdkRoot)
	if err != nil {
		return Catalog{}, err
	}
	if err := ApplyStatuses(operations, supportedIDs); err != nil {
		return Catalog{}, err
	}
	return Catalog{SDKVersion: sdkVersion, Operations: operations}, nil
}

// ApplyStatuses marks explicitly registered operations as supported, applies
// curated exclusions, and defers every other discovered operation. Unknown
// registry entries are errors so a typo cannot silently reduce coverage.
func ApplyStatuses(operations []Operation, supportedIDs []string) error {
	byID := make(map[string]*Operation, len(operations))
	for i := range operations {
		id := operations[i].ID
		if _, exists := byID[id]; exists {
			return fmt.Errorf("duplicate SDK operation ID %q", id)
		}
		byID[id] = &operations[i]
	}

	supported := make(map[string]struct{}, len(supportedIDs))
	for _, id := range supportedIDs {
		if err := ValidateID(id); err != nil {
			return err
		}
		if _, exists := supported[id]; exists {
			continue
		}
		supported[id] = struct{}{}
	}

	for id := range supported {
		if _, exists := byID[id]; !exists {
			return fmt.Errorf("supported registry contains unknown SDK operation %q", id)
		}
		if reason, excluded := exclusions[id]; excluded {
			return fmt.Errorf("supported registry includes excluded operation %q: %s", id, reason)
		}
	}

	for i := range operations {
		operation := &operations[i]
		if reason, excluded := exclusions[operation.ID]; excluded {
			operation.Status = StatusExcluded
			operation.Reason = reason
			continue
		}
		if _, enabled := supported[operation.ID]; enabled {
			operation.Status = StatusSupported
			operation.Reason = "listed in the supported operation registry"
			continue
		}
		operation.Status = StatusDeferred
		if operation.Class == ClassUnknown {
			operation.Reason = "not in the supported operation registry; SDK source did not provide enough HTTP evidence to classify this operation"
		} else {
			operation.Reason = "not listed in the supported operation registry"
		}
	}
	return nil
}

// ValidateID checks the stable package.Client.Method form used by the registry.
func ValidateID(id string) error {
	parts := splitID(id)
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return fmt.Errorf("invalid operation ID %q: expected package.Client.Method", id)
	}
	for _, r := range id {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' {
			return fmt.Errorf("invalid operation ID %q: whitespace is not allowed", id)
		}
	}
	return nil
}

func splitID(id string) []string {
	parts := make([]string, 0, 3)
	start := 0
	for i := 0; i < len(id); i++ {
		if id[i] == '.' {
			parts = append(parts, id[start:i])
			start = i + 1
		}
	}
	return append(parts, id[start:])
}

func sortOperations(operations []Operation) {
	sort.Slice(operations, func(i, j int) bool {
		return operations[i].ID < operations[j].ID
	})
}
