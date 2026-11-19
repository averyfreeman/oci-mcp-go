package inventory

import (
	"fmt"
	"strings"
)

type classOverride struct {
	httpMethod string
	class      string
	evidence   string
}

// classOverrides records the three SDK POST operations that submit queries and
// return results without mutating OCI resources. Their request and response
// types were reviewed to distinguish query semantics from writes.
var classOverrides = map[string]classOverride{
	"monitoring.MonitoringClient.ListMetrics": {
		httpMethod: "POST",
		class:      ClassRead,
		evidence:   "the request supplies metric filters and the response returns metric definitions; this POST does not mutate a resource",
	},
	"monitoring.MonitoringClient.SummarizeMetricsData": {
		httpMethod: "POST",
		class:      ClassRead,
		evidence:   "the request supplies an MQL query and time window and the response returns aggregated datapoints; this POST does not mutate a resource",
	},
	"resourcesearch.ResourceSearchClient.SearchResources": {
		httpMethod: "POST",
		class:      ClassRead,
		evidence:   "the request supplies resource-search criteria and the response returns matching resources; this POST does not mutate a resource",
	},
}

// ClassifyOperations uses source HTTP methods except for reviewed query
// operations whose POST method carries a read-only query body. An override is
// rejected if the pinned SDK changes its method so that drift requires review.
func ClassifyOperations(operations []Operation) error {
	for i := range operations {
		operation := &operations[i]
		operation.Class = classForHTTPMethod(operation.HTTPMethod)
		if operation.HTTPMethod == "" {
			operation.ClassEvidence = "SDK source did not expose a literal HTTP method; class remains unknown"
		} else if operation.Class == ClassUnknown {
			operation.ClassEvidence = fmt.Sprintf("SDK source exposes HTTP %s, which is not classified as read or write; class remains unknown", operation.HTTPMethod)
		} else {
			operation.ClassEvidence = fmt.Sprintf("SDK source HTTP %s maps to class %s", operation.HTTPMethod, operation.Class)
		}

		override, ok := classOverrides[operation.ID]
		if !ok {
			continue
		}
		if !strings.EqualFold(operation.HTTPMethod, override.httpMethod) {
			return fmt.Errorf("class override for %s expects HTTP %s, got %q", operation.ID, override.httpMethod, operation.HTTPMethod)
		}
		operation.Class = override.class
		operation.ClassEvidence = "reviewed read override: " + override.evidence + "; SDK source: " + operation.Evidence
	}
	return nil
}
