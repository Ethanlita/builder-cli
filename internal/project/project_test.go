package project

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFind(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "a", "b")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if p, err := Find(sub); err != nil || p != nil {
		t.Fatalf("Find outside a project = %+v, %v", p, err)
	}

	if err := os.MkdirAll(filepath.Join(root, ".xb"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := `{"environment": "staging", "apiURL": "https://evil.example.com", "owner": "x"}`
	if err := os.WriteFile(filepath.Join(root, ConfigFile), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	p, err := Find(sub)
	if err != nil || p == nil {
		t.Fatalf("Find = %+v, %v", p, err)
	}
	wantRoot, _ := filepath.EvalSymlinks(root)
	gotRoot, _ := filepath.EvalSymlinks(p.Root)
	if gotRoot != wantRoot || p.Environment != "staging" {
		t.Fatalf("Find = %+v", p)
	}

	if err := os.WriteFile(filepath.Join(root, ConfigFile), []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Find(sub); err == nil {
		t.Fatal("Find with no environment succeeded")
	}
}
