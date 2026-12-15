package main

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

func TestInitCheckAndPack(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "demo")
	if err := cmdInit([]string{"-id", "acme.demo", "-name", "Acme Demo", "-keyword", "demo", dir}); err != nil {
		t.Fatalf("cmdInit: %v", err)
	}
	if err := cmdCheck([]string{dir}); err != nil {
		t.Fatalf("cmdCheck before build: %v", err)
	}
	// Create a dummy executable to test pack.
	if err := os.WriteFile(filepath.Join(dir, "demo.exe"), []byte("MZdummy"), 0o755); err != nil {
		t.Fatal(err)
	}
	outZip := filepath.Join(t.TempDir(), "acme.demo.zip")
	if err := cmdPack([]string{"-out", outZip, dir}); err != nil {
		t.Fatalf("cmdPack: %v", err)
	}
	zr, err := zip.OpenReader(outZip)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	names := map[string]bool{}
	for _, f := range zr.File {
		names[f.Name] = true
	}
	if !names["plugin.json"] || !names["demo.exe"] {
		t.Fatalf("packed files = %v, want plugin.json and demo.exe", names)
	}
	if names["main.go"] || names["go.mod"] {
		t.Fatalf("source files should not be packed: %v", names)
	}
}
