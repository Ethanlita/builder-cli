package lock

import (
	"bufio"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

const helperEnv = "XB_LOCK_TEST_HELPER"

// TestMain lets the test binary act as a process that holds a lock until it
// is killed.
func TestMain(m *testing.M) {
	if path := os.Getenv(helperEnv); path != "" {
		l, err := Acquire(context.Background(), path, 5*time.Second)
		if err != nil {
			os.Stdout.WriteString("error: " + err.Error() + "\n")
			os.Exit(1)
		}
		os.Stdout.WriteString("locked\n")
		time.Sleep(time.Minute)
		l.Release()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// holdInOtherProcess starts a process that holds the lock at path and
// returns it once the lock is held.
func holdInOtherProcess(t *testing.T, path string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), helperEnv+"="+path)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil || line != "locked\n" {
		t.Fatalf("helper: %q, %v", line, err)
	}
	return cmd
}

func TestAcquireCreatesDirAndReleases(t *testing.T) {
	path := filepath.Join(t.TempDir(), "locks", "s")
	l, err := Acquire(context.Background(), path, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Release(); err != nil {
		t.Fatal(err)
	}
	l, err = Acquire(context.Background(), path, time.Second)
	if err != nil {
		t.Fatalf("reacquire: %v", err)
	}
	l.Release()
}

func TestAcquireExcludesOtherProcessesAndTimesOut(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s")
	holder := holdInOtherProcess(t, path)

	start := time.Now()
	_, err := Acquire(context.Background(), path, 300*time.Millisecond)
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("Acquire while held elsewhere = %v, want ErrTimeout", err)
	}
	if d := time.Since(start); d < 300*time.Millisecond {
		t.Fatalf("returned after %s, before the timeout", d)
	}

	// The lock is released when its holder dies, and the lock file staying
	// behind does not matter.
	holder.Process.Kill()
	holder.Wait()
	l, err := Acquire(context.Background(), path, 5*time.Second)
	if err != nil {
		t.Fatalf("Acquire after holder exited: %v", err)
	}
	l.Release()
}

func TestAcquireWaitsForRelease(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s")
	holder := holdInOtherProcess(t, path)
	go func() {
		time.Sleep(200 * time.Millisecond)
		holder.Process.Kill()
	}()
	l, err := Acquire(context.Background(), path, 5*time.Second)
	if err != nil {
		t.Fatalf("Acquire = %v, want it to wait for the holder", err)
	}
	l.Release()
}
