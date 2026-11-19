package server

import (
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
