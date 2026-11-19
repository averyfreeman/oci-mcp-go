package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"regexp"

	"github.com/oracle/oci-go-sdk/v65/common"
)

type dispatchError struct {
	cause     error
	uncertain bool
}

func (e *dispatchError) Error() string { return e.cause.Error() }
func (e *dispatchError) Unwrap() error { return e.cause }

func writeError(err error) error {
	if err == nil {
		return nil
	}
	svc, ok := common.IsServiceError(err)
	uncertain := !ok || svc.GetHTTPStatusCode() >= 500 || svc.GetHTTPStatusCode() == 408 || svc.GetHTTPStatusCode() == 429
	return &dispatchError{cause: serviceError(err), uncertain: uncertain}
}

func addWrite[T any](r *Registry, id, area, summary string,
	check func(context.Context, T) (map[string]any, error),
	dispatch func(context.Context, T, map[string]any, string) (map[string]any, error),
) {
	op := operation{ID: id, Area: area, Class: "write", Summary: summary, Fields: []string{"id", "state", "requestId", "workRequestId"}}
	add(r, op, check)
	op = r.operations[id]
	op.prepare = op.run
	op.run = nil
	op.apply = func(ctx context.Context, args, before map[string]any, requestID string) (map[string]any, error) {
		current, err := op.prepare(ctx, args)
		if err != nil {
			return nil, err
		}
		oldJSON, err := json.Marshal(before)
		if err != nil {
			return nil, err
		}
		newJSON, err := json.Marshal(current)
		if err != nil {
			return nil, err
		}
		if !bytes.Equal(oldJSON, newJSON) {
			return nil, errors.New("approved preconditions have changed; prepare a new plan")
		}
		data, err := json.Marshal(args)
		if err != nil {
			return nil, err
		}
		var request T
		if err := json.Unmarshal(data, &request); err != nil {
			return nil, err
		}
		return dispatch(ctx, request, before, requestID)
	}
	r.operations[id] = op
}

func requestMetadata() common.RequestMetadata {
	policy := common.NoRetryPolicy()
	return common.RequestMetadata{RetryPolicy: &policy}
}

func effect(id, requestID, workRequestID *string, state string) map[string]any {
	result := map[string]any{}
	if id != nil {
		result["id"] = *id
	}
	if requestID != nil {
		result["requestId"] = *requestID
	}
	if workRequestID != nil && *workRequestID != "" {
		result["workRequestId"] = *workRequestID
	}
	if state != "" {
		result["state"] = state
	}
	return result
}

var namePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)

func validateName(name string) error {
	if !namePattern.MatchString(name) {
		return errors.New("use a name of 1–64 letters, numbers, dots, underscores or hyphens")
	}
	return nil
}

func requireETag(etag *string) (string, error) {
	if value(etag) == "" {
		return "", errors.New("OCI did not supply the required resource ETag")
	}
	return *etag, nil
}

type tagArgs struct {
	scopedID
	Tags map[string]string `json:"tags"`
}

func validateTags(tags map[string]string) error {
	if len(tags) == 0 || len(tags) > 20 {
		return errors.New("provide 1–20 free-form tags")
	}
	for key, val := range tags {
		if !namePattern.MatchString(key) || len(val) > 256 {
			return errors.New("invalid free-form tag key or value")
		}
	}
	return nil
}

func mergeTags(current, changes map[string]string) map[string]string {
	result := make(map[string]string, len(current)+len(changes))
	for k, v := range current {
		result[k] = v
	}
	for k, v := range changes {
		result[k] = v
	}
	return result
}

func previewString(preview map[string]any, key string) *string {
	v, _ := preview[key].(string)
	return optional(v)
}
