package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/oracle/oci-go-sdk/v65/common"
	"github.com/oracle/oci-go-sdk/v65/objectstorage"
)

func TestCreateBucketIsPrivateScopedStableAndUsesRequestIDs(t *testing.T) {
	var createCalls, namespaceCalls int
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/n" {
			namespaceCalls++
			writeBucketJSON(w, http.StatusOK, `"tenant-ns"`)
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/n/tenant-ns/b" {
			createCalls++
			if got := r.Header.Get("opc-client-request-id"); got != "client-create-1" {
				t.Errorf("opc-client-request-id = %q", got)
			}
			if got := r.Header.Get("opc-retry-token"); got != "" {
				t.Errorf("unexpected retry token = %q", got)
			}
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode CreateBucket body: %v", err)
			}
			if body["name"] != "stable-logs" || body["compartmentId"] != "allowed" || body["publicAccessType"] != "NoPublicAccess" {
				t.Errorf("CreateBucket body = %#v", body)
			}
			w.Header().Set("opc-request-id", "service-create-1")
			bucketResponse(w, "stable-logs", "allowed", "etag-created", `{"publicAccessType":"NoPublicAccess"}`)
			return
		}
		t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		http.NotFound(w, r)
	}))
	defer endpoint.Close()
	client := bucketClient(endpoint)
	registry := NewRegistry("tenancy", "region", []string{"allowed"})
	registerBucketWrites(registry, &client)
	op := registry.operations["objectstorage.ObjectStorageClient.CreateBucket"]
	if op.ID == "" {
		t.Fatal("CreateBucket was not registered")
	}
	input := map[string]any{"compartmentId": "allowed", "name": "stable-logs"}
	if err := op.validate(input); err != nil {
		t.Fatalf("CreateBucket input validation: %v", err)
	}
	before, err := op.prepare(context.Background(), input)
	if err != nil || before["namespace"] != "tenant-ns" {
		t.Fatalf("CreateBucket preview = %#v, %v", before, err)
	}
	result, err := op.apply(context.Background(), input, before, "client-create-1")
	if err != nil {
		t.Fatalf("CreateBucket apply: %v", err)
	}
	if result["id"] != "stable-logs" || result["requestId"] != "service-create-1" || result["state"] != "created" {
		t.Errorf("CreateBucket result = %#v", result)
	}
	if createCalls != 1 || namespaceCalls != 2 {
		t.Errorf("CreateBucket calls = create %d, namespace %d; want 1 and prepare/apply namespace checks", createCalls, namespaceCalls)
	}
}

func TestCreateBucketRejectsOutOfScopeAndInvalidNamesBeforeWriting(t *testing.T) {
	var requests int
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		writeBucketJSON(w, http.StatusOK, `"tenant-ns"`)
	}))
	defer endpoint.Close()
	client := bucketClient(endpoint)
	registry := NewRegistry("tenancy", "region", []string{"allowed"})
	registerBucketWrites(registry, &client)
	op := registry.operations["objectstorage.ObjectStorageClient.CreateBucket"]
	if _, err := op.prepare(context.Background(), map[string]any{"compartmentId": "other", "name": "safe-name"}); err == nil {
		t.Fatal("CreateBucket accepted an out-of-scope compartment")
	}
	if _, err := op.prepare(context.Background(), map[string]any{"compartmentId": "allowed", "name": "bad/name"}); err == nil {
		t.Fatal("CreateBucket accepted an invalid bucket name")
	}
	if requests != 0 {
		t.Errorf("made %d requests before rejecting invalid input", requests)
	}
}

func TestCreateBucketDoesNotRetryARejectedMutation(t *testing.T) {
	var createCalls int
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/n" {
			writeBucketJSON(w, http.StatusOK, `"tenant-ns"`)
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/n/tenant-ns/b" {
			createCalls++
			http.Error(w, "temporary service failure", http.StatusInternalServerError)
			return
		}
		t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		http.NotFound(w, r)
	}))
	defer endpoint.Close()
	client := bucketClient(endpoint)
	registry := NewRegistry("tenancy", "region", []string{"allowed"})
	registerBucketWrites(registry, &client)
	op := registry.operations["objectstorage.ObjectStorageClient.CreateBucket"]
	input := map[string]any{"compartmentId": "allowed", "name": "stable-logs"}
	before, err := op.prepare(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	_, err = op.apply(context.Background(), input, before, "client-create-2")
	var dispatched *dispatchError
	if !errors.As(err, &dispatched) || !dispatched.uncertain {
		t.Fatalf("CreateBucket error = %v, want uncertain dispatchError", err)
	}
	if createCalls != 1 {
		t.Errorf("CreateBucket mutation calls = %d, want one SDK attempt", createCalls)
	}
}

func TestUpdateBucketMergesTagsWithETagAndRequestIDs(t *testing.T) {
	var updateCalls int
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/n":
			writeBucketJSON(w, http.StatusOK, `"tenant-ns"`)
		case r.Method == http.MethodGet && r.URL.Path == "/n/tenant-ns/b/logs":
			w.Header().Set("etag", "etag-1")
			bucketResponse(w, "logs", "allowed", "etag-body", `{"publicAccessType":"NoPublicAccess","freeformTags":{"keep":"yes","team":"old"}}`)
		case r.Method == http.MethodPost && r.URL.Path == "/n/tenant-ns/b/logs":
			updateCalls++
			if got := r.Header.Get("if-match"); got != "etag-1" {
				t.Errorf("If-Match = %q", got)
			}
			if got := r.Header.Get("opc-client-request-id"); got != "client-update-1" {
				t.Errorf("opc-client-request-id = %q", got)
			}
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode UpdateBucket body: %v", err)
			}
			tags, _ := body["freeformTags"].(map[string]any)
			if tags["keep"] != "yes" || tags["team"] != "new" || tags["added"] != "value" {
				t.Errorf("UpdateBucket freeform tags = %#v", tags)
			}
			w.Header().Set("opc-request-id", "service-update-1")
			bucketResponse(w, "logs", "allowed", "etag-2", `{"publicAccessType":"NoPublicAccess","freeformTags":{"keep":"yes","team":"new","added":"value"}}`)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer endpoint.Close()
	client := bucketClient(endpoint)
	registry := NewRegistry("tenancy", "region", []string{"allowed"})
	registerBucketWrites(registry, &client)
	op := registry.operations["objectstorage.ObjectStorageClient.UpdateBucket"]
	input := map[string]any{"compartmentId": "allowed", "bucket": "logs", "tags": map[string]any{"team": "new", "added": "value"}}
	if err := op.validate(input); err != nil {
		t.Fatal(err)
	}
	before, err := op.prepare(context.Background(), input)
	if err != nil || before["etag"] != "etag-1" {
		t.Fatalf("UpdateBucket preview = %#v, %v", before, err)
	}
	result, err := op.apply(context.Background(), input, before, "client-update-1")
	if err != nil {
		t.Fatalf("UpdateBucket apply: %v", err)
	}
	if result["id"] != "logs" || result["requestId"] != "service-update-1" || result["state"] != "updated" {
		t.Errorf("UpdateBucket result = %#v", result)
	}
	if updateCalls != 1 {
		t.Errorf("UpdateBucket mutation calls = %d, want 1", updateCalls)
	}
}

func TestUpdateBucketRejectsStaleETagAndPublicBuckets(t *testing.T) {
	currentETag := "etag-1"
	publicAccess := "NoPublicAccess"
	var updates int
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/n":
			writeBucketJSON(w, http.StatusOK, `"tenant-ns"`)
		case r.Method == http.MethodGet && r.URL.Path == "/n/tenant-ns/b/logs":
			w.Header().Set("etag", currentETag)
			bucketResponse(w, "logs", "allowed", "etag-body", `{"publicAccessType":"`+publicAccess+`","freeformTags":{}}`)
		case r.Method == http.MethodPost:
			updates++
			bucketResponse(w, "logs", "allowed", "etag-body", `{}`)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer endpoint.Close()
	client := bucketClient(endpoint)
	registry := NewRegistry("tenancy", "region", []string{"allowed"})
	registerBucketWrites(registry, &client)
	op := registry.operations["objectstorage.ObjectStorageClient.UpdateBucket"]
	input := map[string]any{"compartmentId": "allowed", "bucket": "logs", "tags": map[string]any{"team": "new"}}
	before, err := op.prepare(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	currentETag = "etag-2"
	if _, err := op.apply(context.Background(), input, before, "client-update-2"); err == nil || updates != 0 {
		t.Fatalf("stale UpdateBucket apply error = %v, updates = %d", err, updates)
	}
	currentETag = "etag-1"
	publicAccess = "ObjectRead"
	if _, err := op.prepare(context.Background(), input); err == nil || updates != 0 {
		t.Fatalf("public bucket UpdateBucket preview error = %v, updates = %d", err, updates)
	}
}

func TestDeleteBucketVerifiesAllEmptyPagesBeforeUsingETag(t *testing.T) {
	var objectPages, versionPages, uploadPages, deletes int
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/n":
			writeBucketJSON(w, http.StatusOK, `"tenant-ns"`)
		case r.Method == http.MethodGet && r.URL.Path == "/n/tenant-ns/b/logs":
			w.Header().Set("etag", "etag-1")
			bucketResponse(w, "logs", "allowed", "etag-body", `{"publicAccessType":"NoPublicAccess"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/n/tenant-ns/b/logs/o":
			objectPages++
			if objectPages%2 == 1 {
				writeBucketJSON(w, http.StatusOK, `{"objects":[],"nextStartWith":"object-page-2"}`)
			} else {
				if got := r.URL.Query().Get("start"); got != "object-page-2" {
					t.Errorf("object continuation start = %q", got)
				}
				writeBucketJSON(w, http.StatusOK, `{"objects":[],"nextStartWith":null}`)
			}
		case r.Method == http.MethodGet && r.URL.Path == "/n/tenant-ns/b/logs/objectversions":
			versionPages++
			if versionPages%2 == 1 {
				w.Header().Set("opc-next-page", "versions-page-2")
				writeBucketJSON(w, http.StatusOK, `{"items":[],"prefixes":[]}`)
			} else {
				if got := r.URL.Query().Get("page"); got != "versions-page-2" {
					t.Errorf("version continuation page = %q", got)
				}
				writeBucketJSON(w, http.StatusOK, `{"items":[],"prefixes":[]}`)
			}
		case r.Method == http.MethodGet && r.URL.Path == "/n/tenant-ns/b/logs/u":
			uploadPages++
			if uploadPages%2 == 1 {
				w.Header().Set("opc-next-page", "uploads-page-2")
				writeBucketJSON(w, http.StatusOK, `[]`)
			} else {
				if got := r.URL.Query().Get("page"); got != "uploads-page-2" {
					t.Errorf("upload continuation page = %q", got)
				}
				writeBucketJSON(w, http.StatusOK, `[]`)
			}
		case r.Method == http.MethodDelete && r.URL.Path == "/n/tenant-ns/b/logs":
			deletes++
			if got := r.Header.Get("if-match"); got != "etag-1" {
				t.Errorf("DeleteBucket If-Match = %q", got)
			}
			if got := r.Header.Get("opc-client-request-id"); got != "client-delete-1" {
				t.Errorf("DeleteBucket opc-client-request-id = %q", got)
			}
			w.Header().Set("opc-request-id", "service-delete-1")
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer endpoint.Close()
	client := bucketClient(endpoint)
	registry := NewRegistry("tenancy", "region", []string{"allowed"})
	registerBucketWrites(registry, &client)
	op := registry.operations["objectstorage.ObjectStorageClient.DeleteBucket"]
	input := map[string]any{"compartmentId": "allowed", "bucket": "logs"}
	if err := op.validate(input); err != nil {
		t.Fatal(err)
	}
	before, err := op.prepare(context.Background(), input)
	if err != nil || before["etag"] != "etag-1" || before["empty"] != true {
		t.Fatalf("DeleteBucket preview = %#v, %v", before, err)
	}
	result, err := op.apply(context.Background(), input, before, "client-delete-1")
	if err != nil {
		t.Fatalf("DeleteBucket apply: %v", err)
	}
	if result["id"] != "logs" || result["requestId"] != "service-delete-1" || result["state"] != "deleteAccepted" {
		t.Errorf("DeleteBucket result = %#v", result)
	}
	if objectPages != 4 || versionPages != 4 || uploadPages != 4 || deletes != 1 {
		t.Errorf("DeleteBucket page/delete calls = objects %d, versions %d, uploads %d, deletes %d", objectPages, versionPages, uploadPages, deletes)
	}
}

func TestDeleteBucketRejectsContentBadScopeAndPaginationCycles(t *testing.T) {
	for _, tc := range []struct {
		name         string
		bucketName   string
		compartment  string
		publicAccess string
		objectsJSON  string
		versionsJSON string
		uploadsJSON  string
	}{
		{name: "wrong compartment", bucketName: "logs", compartment: "other", publicAccess: "NoPublicAccess"},
		{name: "wrong bucket name", bucketName: "other", compartment: "allowed", publicAccess: "NoPublicAccess"},
		{name: "public bucket", bucketName: "logs", compartment: "allowed", publicAccess: "ObjectRead"},
		{name: "objects", bucketName: "logs", compartment: "allowed", publicAccess: "NoPublicAccess", objectsJSON: `{"objects":[{"name":"object-1"}]}`},
		{name: "object versions", bucketName: "logs", compartment: "allowed", publicAccess: "NoPublicAccess", versionsJSON: `{"items":[{"name":"old","versionId":"v1","isDeleteMarker":false}]}`},
		{name: "multipart uploads", bucketName: "logs", compartment: "allowed", publicAccess: "NoPublicAccess", uploadsJSON: `[{"namespace":"tenant-ns","bucket":"logs","object":"part","uploadId":"u1","timeCreated":"2026-01-01T00:00:00Z"}]`},
		{name: "repeated object cursor", bucketName: "logs", compartment: "allowed", publicAccess: "NoPublicAccess", objectsJSON: `{"objects":[],"nextStartWith":"loop"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var deleteCalls, objectCalls int
			endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodGet && r.URL.Path == "/n":
					writeBucketJSON(w, http.StatusOK, `"tenant-ns"`)
				case r.Method == http.MethodGet && r.URL.Path == "/n/tenant-ns/b/logs":
					w.Header().Set("etag", "etag-1")
					bucketResponse(w, tc.bucketName, tc.compartment, "etag-body", `{"publicAccessType":"`+tc.publicAccess+`"}`)
				case r.Method == http.MethodGet && r.URL.Path == "/n/tenant-ns/b/logs/o":
					objectCalls++
					body := tc.objectsJSON
					if body == "" {
						body = `{"objects":[]}`
					}
					writeBucketJSON(w, http.StatusOK, body)
				case r.Method == http.MethodGet && r.URL.Path == "/n/tenant-ns/b/logs/objectversions":
					body := tc.versionsJSON
					if body == "" {
						body = `{"items":[]}`
					}
					writeBucketJSON(w, http.StatusOK, body)
				case r.Method == http.MethodGet && r.URL.Path == "/n/tenant-ns/b/logs/u":
					body := tc.uploadsJSON
					if body == "" {
						body = `[]`
					}
					writeBucketJSON(w, http.StatusOK, body)
				case r.Method == http.MethodDelete:
					deleteCalls++
					w.WriteHeader(http.StatusNoContent)
				default:
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer endpoint.Close()
			client := bucketClient(endpoint)
			registry := NewRegistry("tenancy", "region", []string{"allowed"})
			registerBucketWrites(registry, &client)
			op := registry.operations["objectstorage.ObjectStorageClient.DeleteBucket"]
			input := map[string]any{"compartmentId": "allowed", "bucket": "logs"}
			_, err := op.prepare(context.Background(), input)
			if err == nil {
				t.Fatal("DeleteBucket preview accepted a nonempty, unsafe, or incomplete bucket")
			}
			if deleteCalls != 0 {
				t.Errorf("DeleteBucket made %d mutations after failed preflight", deleteCalls)
			}
			if tc.name == "repeated object cursor" && objectCalls != 2 {
				t.Errorf("repeated object cursor caused %d scans, want immediate fail-closed after 2", objectCalls)
			}
		})
	}
}

func bucketClient(endpoint *httptest.Server) objectstorage.ObjectStorageClient {
	return objectstorage.ObjectStorageClient{BaseClient: common.BaseClient{Host: endpoint.URL, UserAgent: "oci-mcp-test", HTTPClient: endpoint.Client(), Signer: testSigner{}}}
}

func bucketResponse(w http.ResponseWriter, name, compartment, etag, extraJSON string) {
	w.Header().Set("Content-Type", "application/json")
	if extraJSON == "" {
		extraJSON = `{}`
	}
	_, _ = w.Write([]byte(`{"namespace":"tenant-ns","name":"` + name + `","compartmentId":"` + compartment + `","metadata":{},"createdBy":"test","timeCreated":"2026-01-01T00:00:00Z","etag":"` + etag + `"` + trimJSONBrace(extraJSON) + `}`))
}

func trimJSONBrace(raw string) string {
	if len(raw) < 2 || raw[0] != '{' || raw[len(raw)-1] != '}' {
		return "," + raw
	}
	if len(raw) == 2 {
		return ""
	}
	return "," + raw[1:len(raw)-1]
}

func writeBucketJSON(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(body))
}
