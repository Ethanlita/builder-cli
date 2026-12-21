package project

import (
	"os"
	"path/filepath"
	"runtime"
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

func TestFindStopsOnUnreadableConfig(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs Unix permissions")
	}
	root := t.TempDir()
	sub := filepath.Join(root, "inner")
	for _, d := range []string{root, sub} {
		if err := os.MkdirAll(filepath.Join(d, ".xb"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(filepath.Join(root, ConfigFile), []byte(`{"environment":"outer"}`), 0o644)
	inner := filepath.Join(sub, ConfigFile)
	os.WriteFile(inner, []byte(`{"environment":"inner"}`), 0o644)
	if err := os.Chmod(inner, 0); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(inner, 0o644)
	if p, err := Find(sub); err == nil {
		t.Fatalf("Find = %+v, want an error instead of the outer project", p)
	}
}

func TestFindSkipsXbFile(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "inner")
	os.MkdirAll(filepath.Join(root, ".xb"), 0o755)
	os.WriteFile(filepath.Join(root, ConfigFile), []byte(`{"environment":"outer"}`), 0o644)
	os.MkdirAll(sub, 0o755)
	os.WriteFile(filepath.Join(sub, ".xb"), nil, 0o644)
	p, err := Find(sub)
	if err != nil || p == nil || p.Environment != "outer" {
		t.Fatalf("Find = %+v, %v", p, err)
	}
}
