package main

import (
	"crypto/sha256"
	"encoding/hex"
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

func TestReusableAssets(t *testing.T) {
	const repo = "FluentLauncher/FluentLauncher-plugins"
	iconBytes := []byte("fake-png-bytes")
	iconSum := sha256.Sum256(iconBytes)
	zipSum := sha256.Sum256([]byte("fake-zip-bytes"))

	prev := entry{
		ID:              "official.echo",
		Version:         "1.0.5",
		ProtocolVersion: 1,
		Platforms: map[string]asset{
			"windows-amd64": {
				URL:    "https://github.com/" + repo + "/releases/download/v1.0.28/official.echo-1.0.5-windows-amd64.zip",
				SHA256: hex.EncodeToString(zipSum[:]),
				Size:   14,
			},
		},
		Icon: &asset{
			URL:    "https://github.com/" + repo + "/releases/download/v1.0.28/official.echo-1.0.5-icon.png",
			SHA256: hex.EncodeToString(iconSum[:]),
			Size:   int64(len(iconBytes)),
		},
	}

	// Unchanged plugin with matching version and icon reuses prior release assets.
	platforms, icon, ok := reusableAssets(repo, prev, true, false, "1.0.5", 1, iconBytes)
	if !ok || platforms["windows-amd64"].URL != prev.Platforms["windows-amd64"].URL || icon == nil || icon.URL != prev.Icon.URL {
		t.Fatalf("expected asset reuse, got ok=%v platforms=%+v icon=%+v", ok, platforms, icon)
	}

	// Changed plugin must rebuild.
	if _, _, ok := reusableAssets(repo, prev, true, true, "1.0.5", 1, iconBytes); ok {
		t.Fatal("changed plugin must not reuse prior assets")
	}

	// Version bump must rebuild.
	if _, _, ok := reusableAssets(repo, prev, true, false, "1.0.6", 1, iconBytes); ok {
		t.Fatal("version-bumped plugin must not reuse prior assets")
	}

	// Icon content change must rebuild even if version matches.
	if _, _, ok := reusableAssets(repo, prev, true, false, "1.0.5", 1, []byte("different-png")); ok {
		t.Fatal("modified icon must not reuse prior assets")
	}

	// Cross-repository URL must be rejected.
	bad := prev
	bad.Platforms = map[string]asset{
		"windows-amd64": {
			URL:    "https://github.com/other/repo/releases/download/v1.0.28/official.echo-1.0.5-windows-amd64.zip",
			SHA256: hex.EncodeToString(zipSum[:]),
			Size:   14,
		},
	}
	if _, _, ok := reusableAssets(repo, bad, true, false, "1.0.5", 1, iconBytes); ok {
		t.Fatal("foreign repository URL must not be reused")
	}
}

func TestReleasePlanStringListUnmarshal(t *testing.T) {
	var single releasePlan
	if err := json.Unmarshal([]byte(`{"publish":true,"changedPlugins":"official.moyu","previousCatalog":"build/previous-catalog.json"}`), &single); err != nil {
		t.Fatalf("unmarshal scalar changedPlugins: %v", err)
	}
	if len(single.ChangedPlugins) != 1 || single.ChangedPlugins[0] != "official.moyu" {
		t.Fatalf("unexpected scalar changedPlugins: %+v", single.ChangedPlugins)
	}

	var multi releasePlan
	if err := json.Unmarshal([]byte(`{"publish":true,"changedPlugins":["official.moyu","official.echo"]}`), &multi); err != nil {
		t.Fatalf("unmarshal array changedPlugins: %v", err)
	}
	if len(multi.ChangedPlugins) != 2 || multi.ChangedPlugins[1] != "official.echo" {
		t.Fatalf("unexpected array changedPlugins: %+v", multi.ChangedPlugins)
	}
}
