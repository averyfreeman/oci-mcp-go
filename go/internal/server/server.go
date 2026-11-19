package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const maxResultBytes = 64 << 10
const serverVersion = "0.1.0"

type Step struct {
	ID        string         `json:"id"`
	Operation string         `json:"operation"`
	Arguments map[string]any `json:"arguments"`
	Fields    []string       `json:"fields,omitempty"`
}

type ExecuteInput struct {
	Mode      string `json:"mode"`
	Steps     []Step `json:"steps,omitempty"`
	PlanID    string `json:"planId,omitempty"`
	Signature string `json:"signature,omitempty"`
}

type ChangeHandler interface {
	Handle(context.Context, ExecuteInput) (any, error)
}

func NewMCP(registry *Registry, changes ChangeHandler) (*mcp.Server, error) {
	if registry == nil {
		return nil, errors.New("operation registry is required")
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "oci-mcp-go", Version: serverVersion}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "search", Description: "Find enabled OCI operations. Set id to retrieve an operation's exact arguments and result fields.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
		func(_ context.Context, _ *mcp.CallToolRequest, in searchInput) (*mcp.CallToolResult, any, error) {
			result, err := registry.search(in)
			return bounded(result, err)
		})
	mcp.AddTool(server, &mcp.Tool{Name: "execute", Description: "Run scoped OCI reads, prepare an exact change, apply it with signed operator approval, or check plan status."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in ExecuteInput) (*mcp.CallToolResult, any, error) {
			ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			if in.Mode == "run" {
				result, err := registry.read(ctx, in)
				return bounded(result, err)
			}
			if changes == nil {
				return nil, nil, errors.New("change execution is disabled")
			}
			result, err := changes.Handle(ctx, in)
			return bounded(result, err)
		})
	return server, nil
}

func bounded(value any, err error) (*mcp.CallToolResult, any, error) {
	if err != nil {
		return nil, nil, err
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, nil, errors.New("result cannot be encoded")
	}
	if len(raw) > maxResultBytes {
		return nil, nil, errors.New("result exceeds 64 KiB; request fewer steps, narrower fields or a smaller page")
	}
	return nil, value, nil
}

type readResult struct {
	Steps []stepResult `json:"steps"`
}

type stepResult struct {
	ID     string         `json:"id"`
	Result map[string]any `json:"result"`
}

func (r *Registry) read(ctx context.Context, in ExecuteInput) (readResult, error) {
	var result readResult
	if in.PlanID != "" || in.Signature != "" || len(in.Steps) == 0 || len(in.Steps) > 10 {
		return result, errors.New("run requires 1–10 read steps")
	}
	seen := map[string]bool{}
	for _, step := range in.Steps {
		op, exists := r.operations[step.Operation]
		if step.ID == "" || len(step.ID) > 64 || strings.Contains(step.ID, ".") || seen[step.ID] || !exists || op.Class != "read" {
			return result, errors.New("steps need unique IDs without dots and enabled read operations")
		}
		for _, field := range step.Fields {
			if !slices.Contains(op.Fields, field) {
				return result, fmt.Errorf("unknown projection field %q", field)
			}
		}
		seen[step.ID] = true
	}
	prior := map[string]map[string]any{}
	for _, step := range in.Steps {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		op := r.operations[step.Operation]
		args := maps.Clone(step.Arguments)
		for key, value := range args {
			if reference, ok := value.(map[string]any); ok && len(reference) == 1 {
				if ref, ok := reference["$ref"].(string); ok {
					resolved, ok := resultReference(prior, ref)
					if !ok {
						return result, fmt.Errorf("unresolved step reference %q", ref)
					}
					args[key] = resolved
				}
			}
		}
		if _, err := json.Marshal(args); err != nil {
			return result, errors.New("invalid arguments")
		}
		if err := op.validate(args); err != nil {
			return result, fmt.Errorf("%s arguments do not match its input schema", op.ID)
		}
		out, err := op.run(ctx, args)
		if err != nil {
			return result, err
		}
		if len(step.Fields) > 0 {
			projected := map[string]any{}
			for _, field := range step.Fields {
				if value, ok := out[field]; ok {
					projected[field] = value
				}
			}
			out = projected
		}
		prior[step.ID] = out
		result.Steps = append(result.Steps, stepResult{ID: step.ID, Result: out})
		if _, _, err := bounded(result, nil); err != nil {
			return result, err
		}
	}
	return result, nil
}

func resultReference(prior map[string]map[string]any, reference string) (any, bool) {
	path := strings.SplitN(reference, ".", 10)
	if len(path) < 2 || len(path) > 9 {
		return nil, false
	}
	row, ok := prior[path[0]]
	if !ok {
		return nil, false
	}
	var value any = row
	for _, part := range path[1:] {
		switch current := value.(type) {
		case map[string]any:
			value, ok = current[part]
			if !ok {
				return nil, false
			}
		case []any:
			i, err := strconv.Atoi(part)
			if err != nil || i < 0 || i >= len(current) {
				return nil, false
			}
			value = current[i]
		default:
			return nil, false
		}
	}
	return value, true
}
