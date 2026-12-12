package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRewriteManifestVersion(t *testing.T) {
	orig := []byte("{\n  \"id\": \"official.english\",\n  \"version\": \"1.4.0\",\n  \"protocolVersion\": 1,\n  \"nested\": {\"version\": \"1.4.0\"}\n}\n")
	out, err := rewriteManifestVersion(orig, "1.4.0", "1.4.1")
	if err != nil {
		t.Fatalf("rewriteManifestVersion failed: %v", err)
	}
	var m manifest
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatalf("unmarshal rewritten manifest: %v", err)
	}
	if m.Version != "1.4.1" || m.ID != "official.english" {
		t.Fatalf("rewritten manifest = %+v", m)
	}
	if !strings.Contains(string(out), `"nested": {"version": "1.4.0"}`) {
		t.Fatalf("nested version should stay untouched: %s", string(out))
	}
}
