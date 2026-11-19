package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
)

type Registry struct {
	hideWrites      bool
	tenancy, region string
	compartments    map[string]bool
	operations      map[string]operation
}

type operation struct {
	ID       string             `json:"id"`
	Area     string             `json:"area"`
	Class    string             `json:"class"`
	Summary  string             `json:"summary"`
	Fields   []string           `json:"fields,omitempty"`
	Schema   *jsonschema.Schema `json:"inputSchema,omitempty"`
	validate func(map[string]any) error
	run      func(context.Context, map[string]any) (map[string]any, error)
	prepare  func(context.Context, map[string]any) (map[string]any, error)
	apply    func(context.Context, map[string]any, map[string]any, string) (map[string]any, error)
}

func NewRegistry(tenancy, region string, compartments []string) *Registry {
	r := &Registry{tenancy: tenancy, region: region, compartments: map[string]bool{}, operations: map[string]operation{}}
	for _, compartment := range compartments {
		if compartment != "" {
			r.compartments[compartment] = true
		}
	}
	return r
}

func (r *Registry) Select(ids []string) error {
	selected := make(map[string]operation, len(ids))
	for _, id := range ids {
		op, ok := r.operations[id]
		if !ok {
			return fmt.Errorf("operation %q is unavailable", id)
		}
		selected[id] = op
	}
	r.operations = selected
	return nil
}

func (r *Registry) IDs() []string { return slices.Sorted(maps.Keys(r.operations)) }

func (r *Registry) CheckCompartment(id string) error {
	if !r.compartments[id] {
		return errors.New("compartment is outside the configured scope")
	}
	return nil
}

func add[T any](r *Registry, op operation, run func(context.Context, T) (map[string]any, error)) {
	schema, err := jsonschema.For[T](nil)
	if err != nil {
		panic(err)
	}
	extra := jsonschema.Schema{Not: &jsonschema.Schema{}}
	schema.AdditionalProperties = &extra
	resolved, err := schema.Resolve(nil)
	if err != nil {
		panic(err)
	}
	op.Schema = schema
	op.validate = func(input map[string]any) error { return resolved.Validate(input) }
	op.run = func(ctx context.Context, input map[string]any) (map[string]any, error) {
		raw, err := json.Marshal(input)
		if err != nil {
			return nil, err
		}
		var request T
		if err := json.Unmarshal(raw, &request); err != nil {
			return nil, err
		}
		return run(ctx, request)
	}
	if _, exists := r.operations[op.ID]; exists {
		panic("duplicate operation: " + op.ID)
	}
	r.operations[op.ID] = op
}

type searchInput struct {
	Query        string `json:"query,omitempty"`
	ID           string `json:"id,omitempty"`
	Area         string `json:"area,omitempty"`
	Class        string `json:"class,omitempty"`
	Availability string `json:"availability,omitempty"`
	After        string `json:"after,omitempty"`
	Limit        int    `json:"limit,omitempty"`
}

type searchResult struct {
	Operations   []operation `json:"operations"`
	Next         string      `json:"next,omitempty"`
	Availability string      `json:"availability"`
}

func (r *Registry) search(in searchInput) (searchResult, error) {
	result := searchResult{Operations: []operation{}, Availability: "supported"}
	if in.Availability != "" && in.Availability != "supported" {
		return result, nil
	}
	if in.ID != "" {
		if op, ok := r.operations[in.ID]; ok && !(r.hideWrites && op.Class == "write") {
			result.Operations = append(result.Operations, op)
		}
		return result, nil
	}
	limit := in.Limit
	if limit == 0 {
		limit = 10
	}
	if limit < 1 || limit > 25 {
		return result, errors.New("search limit must be between 1 and 25")
	}
	for _, id := range r.IDs() {
		op := r.operations[id]
		if (r.hideWrites && op.Class == "write") || id <= in.After || (in.Area != "" && !strings.EqualFold(op.Area, in.Area)) || (in.Class != "" && op.Class != in.Class) {
			continue
		}
		haystack := strings.ToLower(op.ID + " " + op.Area + " " + op.Summary)
		if !slices.ContainsFunc(strings.Fields(strings.ToLower(in.Query)), func(term string) bool { return !strings.Contains(haystack, term) }) {
			if len(result.Operations) == limit {
				result.Next = result.Operations[limit-1].ID
				break
			}
			op.Schema, op.Fields = nil, nil
			result.Operations = append(result.Operations, op)
		}
	}
	return result, nil
}

func orderedCompartments(r *Registry) []string {
	result := make([]string, 0, len(r.compartments))
	for compartment := range r.compartments {
		result = append(result, compartment)
	}
	sort.Strings(result)
	return result
}
