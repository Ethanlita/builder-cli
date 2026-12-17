package config

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
)

const (
	helperDirEnv = "XB_CONFIG_TEST_DIR"
	helperIDEnv  = "XB_CONFIG_TEST_ID"
	updatesPer   = 20
)

// TestMain lets the test binary act as a process that updates the
// configuration concurrently with others.
func TestMain(m *testing.M) {
	if dir := os.Getenv(helperDirEnv); dir != "" {
		id := os.Getenv(helperIDEnv)
		for j := range updatesPer {
			err := Dir(dir).Update(context.Background(), func(c *Config) error {
				c.Environments = append(c.Environments, Environment{Name: fmt.Sprintf("p%s-%d", id, j), APIURL: "https://example.com"})
				return nil
			})
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestLoadMissing(t *testing.T) {
	c, err := Dir(t.TempDir()).Load()
	if err != nil || len(c.Sessions) != 0 || c.CurrentSession != nil {
		t.Fatalf("Load = %+v, %v", c, err)
	}
}

func TestUpdateRoundTrip(t *testing.T) {
	d := Dir(filepath.Join(t.TempDir(), "xb"))
	s := Session{Environment: "staging", UserID: "42", Name: "curator@staging", Username: "curator", Method: MethodToken, Storage: StorageFile}
	err := d.Update(context.Background(), func(c *Config) error {
		c.Sessions = append(c.Sessions, s)
		k := s.Key()
		c.CurrentSession = &k
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	c, err := d.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cur, ok := c.Current(); !ok || *cur != s {
		t.Fatalf("current = %+v", cur)
	}
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(string(d))
		if err != nil || fi.Mode().Perm() != 0o700 {
			t.Fatalf("dir mode = %v, %v", fi.Mode(), err)
		}
	}
	entries, _ := os.ReadDir(string(d))
	for _, e := range entries {
		if e.Name() != "config.json" && e.Name() != "locks" {
			t.Errorf("unexpected file %s left in the configuration directory", e.Name())
		}
	}
}

func TestUpdateErrorWritesNothing(t *testing.T) {
	d := Dir(t.TempDir())
	want := errors.New("stop")
	err := d.Update(context.Background(), func(c *Config) error {
		c.Environments = append(c.Environments, Environment{Name: "x"})
		return want
	})
	if !errors.Is(err, want) {
		t.Fatalf("Update = %v", err)
	}
	if _, err := os.Stat(d.ConfigFile()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("config.json written: %v", err)
	}
}

func TestUpdateConcurrentProcesses(t *testing.T) {
	d := t.TempDir()
	const procs = 6
	cmds := make([]*exec.Cmd, procs)
	for i := range cmds {
		cmd := exec.Command(os.Args[0], "-test.run=^$")
		cmd.Env = append(os.Environ(), helperDirEnv+"="+d, helperIDEnv+"="+strconv.Itoa(i))
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		cmds[i] = cmd
	}
	for _, cmd := range cmds {
		if err := cmd.Wait(); err != nil {
			t.Fatal(err)
		}
	}
	c, err := Dir(d).Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Environments) != procs*updatesPer {
		t.Fatalf("got %d environments, want %d: updates were lost", len(c.Environments), procs*updatesPer)
	}
	seen := map[string]bool{}
	for _, e := range c.Environments {
		seen[e.Name] = true
	}
	for i := range procs {
		for j := range updatesPer {
			if name := fmt.Sprintf("p%d-%d", i, j); !seen[name] {
				t.Errorf("missing %s", name)
			}
		}
	}
}

func TestSessionHelpers(t *testing.T) {
	a := Session{Environment: "staging", UserID: "1", Name: "a@staging"}
	b := Session{Environment: "prod", UserID: "2", Name: "b@prod"}
	k := a.Key()
	c := &Config{Sessions: []Session{a, b}, CurrentSession: &k}
	if k.String() != "1@staging" {
		t.Error(k.String())
	}
	if got := c.SessionNames("prod"); len(got) != 1 || got[0] != "b@prod" {
		t.Error(got)
	}
	c.RemoveSession(k)
	if len(c.Sessions) != 1 || c.CurrentSession != nil {
		t.Fatalf("after remove: %+v", c)
	}
}
