package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/goplus/builder-cli/internal/clierr"
	"github.com/goplus/builder-cli/internal/config"
	"github.com/goplus/builder-cli/internal/credential"
)

// backend is a fake XBuilder backend that knows a set of access tokens.
type backend struct {
	mu     sync.Mutex
	tokens map[string][2]string // token -> {id, username}
	srv    *httptest.Server
	hits   int
	// onUser, if set, runs before GET /user is answered.
	onUser func()
	// redirectTo, if set, is where GET /redirect points.
	redirectTo string
}

func newBackend(t *testing.T) *backend {
	b := &backend{tokens: map[string][2]string{}}
	b.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b.mu.Lock()
		b.hits++
		u, ok := b.tokens[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
		onUser, redirectTo := b.onUser, b.redirectTo
		b.mu.Unlock()
		if !ok {
			w.Header().Set("WWW-Authenticate", "Bearer")
			w.WriteHeader(http.StatusUnauthorized)
			w.Write([]byte(`{"code":40100,"msg":"Unauthorized"}`))
			return
		}
		switch r.URL.Path {
		case "/user":
			if onUser != nil {
				onUser()
			}
			json.NewEncoder(w).Encode(map[string]string{"id": u[0], "username": u[1]})
		case "/redirect":
			http.Redirect(w, r, redirectTo, http.StatusFound)
		default:
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"code":40400,"msg":"Not found"}`))
		}
	}))
	t.Cleanup(b.srv.Close)
	return b
}

func (b *backend) issue(token, id, username string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.tokens[token] = [2]string{id, username}
}

func (b *backend) revoke(token string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.tokens, token)
}

type fakeKeyring struct {
	mu    sync.Mutex
	items map[string]string
	err   error
	// onSet, if set, runs after a successful Set.
	onSet func()
}

func (k *fakeKeyring) Set(service, user, secret string) error {
	k.mu.Lock()
	if k.err != nil {
		k.mu.Unlock()
		return k.err
	}
	k.items[service+"/"+user] = secret
	onSet := k.onSet
	k.mu.Unlock()
	if onSet != nil {
		onSet()
	}
	return nil
}

func (k *fakeKeyring) Get(service, user string) (string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.err != nil {
		return "", k.err
	}
	s, ok := k.items[service+"/"+user]
	if !ok {
		return "", credential.ErrNotFound
	}
	return s, nil
}

func (k *fakeKeyring) Delete(service, user string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.err != nil {
		return k.err
	}
	if _, ok := k.items[service+"/"+user]; !ok {
		return credential.ErrNotFound
	}
	delete(k.items, service+"/"+user)
	return nil
}

type harness struct {
	t       *testing.T
	dir     config.Dir
	wd      string
	keyring *fakeKeyring
	backend *backend
}

func newHarness(t *testing.T) *harness {
	h := &harness{
		t:       t,
		dir:     config.Dir(filepath.Join(t.TempDir(), "xb")),
		wd:      t.TempDir(),
		keyring: &fakeKeyring{items: map[string]string{}},
		backend: newBackend(t),
	}
	h.ok(h.run("", "env", "add", "local", "--api-url", h.backend.srv.URL))
	h.ok(h.run("", "env", "add", "local2", "--api-url", h.backend.srv.URL))
	return h
}

type result struct {
	code     clierr.ExitCode
	out, err string
}

type runOpts struct {
	stdin    string
	terminal bool
	password string
}

func (h *harness) runWith(o runOpts, args ...string) result {
	var out, errOut bytes.Buffer
	a := &App{
		In:              strings.NewReader(o.stdin),
		Out:             &out,
		Err:             &errOut,
		StdinIsTerminal: func() bool { return o.terminal },
		ReadPassword:    func() ([]byte, error) { return []byte(o.password), nil },
		Getwd:           func() (string, error) { return h.wd, nil },
		Dir:             h.dir,
		Store:           &credential.Store{Dir: h.dir.CredentialsDir(), Service: credential.Service, Keyring: h.keyring, KeyringTimeout: time.Second},
		HTTPClient:      http.DefaultClient,
		Version:         "test",
	}
	code := Run(context.Background(), a, args)
	return result{code: code, out: out.String(), err: errOut.String()}
}

func (h *harness) run(stdin string, args ...string) result {
	return h.runWith(runOpts{stdin: stdin}, args...)
}

func (h *harness) ok(r result) result {
	h.t.Helper()
	if r.code != clierr.ExitOK {
		h.t.Fatalf("exit %d\nstdout: %s\nstderr: %s", r.code, r.out, r.err)
	}
	return r
}

func (h *harness) fail(r result, code clierr.ExitCode, contains string) result {
	h.t.Helper()
	if r.code != code || !strings.Contains(r.err, contains) {
		h.t.Fatalf("exit %d, want %d with %q\nstdout: %s\nstderr: %s", r.code, code, contains, r.out, r.err)
	}
	return r
}

func (h *harness) status() statusJSON {
	h.t.Helper()
	var s statusJSON
	r := h.ok(h.run("", "auth", "status", "--json"))
	if err := json.Unmarshal([]byte(r.out), &s); err != nil {
		h.t.Fatalf("status JSON: %v\n%s", err, r.out)
	}
	return s
}

func (h *harness) projectIn(envName string) {
	h.t.Helper()
	if err := os.MkdirAll(filepath.Join(h.wd, ".xb"), 0o755); err != nil {
		h.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.wd, ".xb", "config.json"), []byte(`{"environment":"`+envName+`"}`), 0o644); err != nil {
		h.t.Fatal(err)
	}
}

func TestLoginWithTokenFromPipe(t *testing.T) {
	h := newHarness(t)
	h.backend.issue("tok-a", "1", "alice")

	r := h.ok(h.run("tok-a\n", "auth", "login", "--with-token", "--env", "local"))
	if r.out != "Signed in as alice@local\n" || r.err != "" {
		t.Fatalf("stdout %q stderr %q", r.out, r.err)
	}
	if h.keyring.items["xb/1@local"] == "" {
		t.Fatalf("credential not in keyring: %v", h.keyring.items)
	}
	s := h.status()
	want := sessionJSON{Name: "alice@local", Environment: "local", APIURL: h.backend.srv.URL, UserID: "1", Username: "alice", Method: "token", Current: true, SignedIn: true, Storage: "keychain"}
	if len(s.Sessions) != 1 || s.Sessions[0] != want {
		t.Fatalf("status = %+v", s)
	}

	r = h.ok(h.run("", "api", "/user"))
	if !strings.Contains(r.out, `"username":"alice"`) {
		t.Fatalf("api /user = %q", r.out)
	}
}

func TestLoginInteractive(t *testing.T) {
	h := newHarness(t)
	h.backend.issue("tok-a", "1", "alice")

	// Without --env the user chooses: first an invalid answer, then the
	// environment by number. local is listed after the three built-ins.
	r := h.ok(h.runWith(runOpts{stdin: "9\n4\n", terminal: true, password: "tok-a"}, "auth", "login", "--with-token"))
	if r.out != "Signed in as alice@local\n" {
		t.Fatalf("stdout %q", r.out)
	}
	for _, want := range []string{"staging", "Choose an environment [1-5]", `No environment "9"`, "Paste the access token"} {
		if !strings.Contains(r.err, want) {
			t.Errorf("stderr lacks %q:\n%s", want, r.err)
		}
	}
	if strings.Contains(r.err, "tok-a") {
		t.Fatal("token echoed")
	}

	// By name, and the prompt is skipped with --env.
	h.backend.issue("tok-b", "2", "bob")
	h.ok(h.runWith(runOpts{stdin: "local2\n", terminal: true, password: "tok-b"}, "auth", "login", "--with-token"))
	r = h.ok(h.runWith(runOpts{terminal: true, password: "tok-b"}, "auth", "login", "--with-token", "--env", "local"))
	if strings.Contains(r.err, "Choose") {
		t.Fatalf("prompted for the environment with --env:\n%s", r.err)
	}

	h.fail(h.runWith(runOpts{stdin: "", terminal: true, password: "tok-a"}, "auth", "login", "--with-token"), clierr.ExitUsage, "no environment chosen")
	h.fail(h.runWith(runOpts{terminal: true, password: ""}, "auth", "login", "--with-token", "--env", "local"), clierr.ExitUsage, "no token given")
}

func TestLoginErrors(t *testing.T) {
	h := newHarness(t)

	r := h.fail(h.run("tok\n", "auth", "login", "--with-token"), clierr.ExitUsage, "error: --env is required\n")
	if !strings.Contains(r.err, "available environments: xbuilder.com, x.qiniu.com, staging, local, local2\n") {
		t.Fatalf("stderr: %s", r.err)
	}
	h.fail(h.run("tok\n", "auth", "login", "--with-token", "--env", "nope"), clierr.ExitUsage, "run: xb env list")
	h.fail(h.run("\n", "auth", "login", "--with-token", "--env", "local"), clierr.ExitUsage, "no token given")
	h.fail(h.run("bad\n", "auth", "login", "--with-token", "--env", "local"), clierr.ExitAuth, "rejected the token")
	h.fail(h.run("", "auth", "login", "--env", "local"), clierr.ExitError, "not available yet")
	if s := h.status(); len(s.Sessions) != 0 {
		t.Fatalf("a failed login created a session: %+v", s)
	}
}

func TestLoginInfersEnvironment(t *testing.T) {
	h := newHarness(t)
	h.backend.issue("tok-a", "1", "alice")
	h.backend.issue("tok-b", "2", "bob")
	h.backend.issue("tok-c", "3", "carol")

	h.ok(h.run("tok-a\n", "auth", "login", "--with-token", "--env", "local2"))
	// The current session's environment.
	r := h.ok(h.run("tok-b\n", "auth", "login", "--with-token"))
	if r.out != "Signed in as bob@local2\n" {
		t.Fatalf("stdout %q", r.out)
	}
	// The project's environment wins over the current session's.
	h.projectIn("local")
	r = h.ok(h.run("tok-c\n", "auth", "login", "--with-token"))
	if r.out != "Signed in as carol@local\n" {
		t.Fatalf("stdout %q", r.out)
	}
	h.projectIn("unknown")
	h.fail(h.run("tok-c\n", "auth", "login", "--with-token"), clierr.ExitError, "which is not defined")
}

func TestRenameAndRelogin(t *testing.T) {
	h := newHarness(t)
	h.backend.issue("tok-1", "1", "alice")
	h.ok(h.run("tok-1\n", "auth", "login", "--with-token", "--env", "local"))

	// User 1 renames to alice2 and signs in again: same session, new name.
	h.backend.issue("tok-1b", "1", "alice2")
	h.ok(h.run("tok-1b\n", "auth", "login", "--with-token", "--env", "local"))
	s := h.status()
	if len(s.Sessions) != 1 || s.Sessions[0].Name != "alice2@local" {
		t.Fatalf("status = %+v", s)
	}

	// User 2 takes over "alice2".
	h.backend.issue("tok-2", "2", "alice2")
	r := h.ok(h.run("tok-2\n", "auth", "login", "--with-token", "--env", "local"))
	if !strings.Contains(r.err, "alice2@local is now shown as id:1@local") {
		t.Fatalf("stderr %q", r.err)
	}
	s = h.status()
	if len(s.Sessions) != 2 || s.Sessions[0].Name != "id:1@local" || s.Sessions[1].Name != "alice2@local" {
		t.Fatalf("status = %+v", s)
	}
	h.ok(h.run("", "auth", "switch", "id:1@local"))
	r = h.ok(h.run("", "api", "/user"))
	if !strings.Contains(r.out, `"id":"1"`) {
		t.Fatalf("api as id:1@local: %s", r.out)
	}
}

func TestKeyringFallbackAndStorageChange(t *testing.T) {
	h := newHarness(t)
	h.backend.issue("tok-1", "1", "alice")
	h.keyring.err = errors.New("no D-Bus")

	r := h.ok(h.run("tok-1\n", "auth", "login", "--with-token", "--env", "local"))
	if !strings.Contains(r.err, "warning: could not use the system credential store") {
		t.Fatalf("stderr %q", r.err)
	}
	file := filepath.Join(h.dir.CredentialsDir(), "1@local")
	if _, err := os.Stat(file); err != nil {
		t.Fatal(err)
	}
	if s := h.status(); s.Sessions[0].Storage != "file" {
		t.Fatalf("status = %+v", s)
	}
	h.ok(h.run("", "api", "/user"))

	// The keyring works again: signing in again moves the credential and
	// deletes the file.
	h.keyring.err = nil
	h.ok(h.run("tok-1\n", "auth", "login", "--with-token", "--env", "local"))
	if s := h.status(); s.Sessions[0].Storage != "keychain" {
		t.Fatalf("status = %+v", s)
	}
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("old credential file kept: %v", err)
	}

	// The keyring cannot be read: authentication error, session kept.
	h.keyring.err = errors.New("sandboxed")
	h.fail(h.run("", "api", "/user"), clierr.ExitAuth, "system credential store")
	h.keyring.err = nil
	if s := h.status(); !s.Sessions[0].SignedIn {
		t.Fatalf("session marked expired: %+v", s)
	}
}

func TestUnauthorizedMarksExpired(t *testing.T) {
	h := newHarness(t)
	h.backend.issue("tok-1", "1", "alice")
	h.ok(h.run("tok-1\n", "auth", "login", "--with-token", "--env", "local"))

	h.backend.revoke("tok-1")
	r := h.fail(h.run("", "api", "/user"), clierr.ExitAuth, "error: session alice@local has expired\n")
	if !strings.Contains(r.err, "run: xb auth login --with-token --env local\n") {
		t.Fatalf("stderr %q", r.err)
	}
	if len(h.keyring.items) != 0 {
		t.Fatalf("credential kept: %v", h.keyring.items)
	}
	s := h.status()
	if len(s.Sessions) != 1 || s.Sessions[0].SignedIn {
		t.Fatalf("status = %+v", s)
	}
	h.fail(h.run("", "api", "/user"), clierr.ExitAuth, "has expired")
	r = h.ok(h.run("", "auth", "status"))
	if !strings.Contains(r.out, "expired") {
		t.Fatalf("status text: %s", r.out)
	}

	// Signing in again restores the session.
	h.backend.issue("tok-2", "1", "alice")
	h.ok(h.run("tok-2\n", "auth", "login", "--with-token", "--env", "local"))
	if s := h.status(); !s.Sessions[0].SignedIn {
		t.Fatalf("status = %+v", s)
	}
	h.ok(h.run("", "api", "/user"))
}

func TestExpireKeepsNewerCredential(t *testing.T) {
	h := newHarness(t)
	h.backend.issue("tok-new", "1", "alice")
	h.ok(h.run("tok-new\n", "auth", "login", "--with-token", "--env", "local"))

	a := &App{Dir: h.dir, Store: &credential.Store{Dir: h.dir.CredentialsDir(), Service: credential.Service, Keyring: h.keyring}}
	c, _ := h.dir.Load()
	err := a.expire(context.Background(), c.Sessions[0], "tok-old")
	if clierr.Code(err) != clierr.ExitAuth || !strings.Contains(err.Error(), "signed in again") {
		t.Fatalf("expire = %v", err)
	}
	if s := h.status(); !s.Sessions[0].SignedIn {
		t.Fatalf("newer session expired: %+v", s)
	}
	h.ok(h.run("", "api", "/user"))
}

func TestSessionSelection(t *testing.T) {
	h := newHarness(t)
	h.backend.issue("tok-a", "1", "alice")
	h.backend.issue("tok-b", "2", "bob")
	h.backend.issue("tok-c", "3", "carol")

	h.fail(h.run("", "api", "/user"), clierr.ExitAuth, "not signed in")
	h.ok(h.run("tok-a\n", "auth", "login", "--with-token", "--env", "local"))
	h.ok(h.run("tok-b\n", "auth", "login", "--with-token", "--env", "local"))
	h.ok(h.run("tok-c\n", "auth", "login", "--with-token", "--env", "local2"))

	who := func(args ...string) string {
		t.Helper()
		r := h.ok(h.run("", append([]string{"api", "/user"}, args...)...))
		var u struct{ Username string }
		json.Unmarshal([]byte(r.out), &u)
		return u.Username
	}
	if got := who(); got != "carol" {
		t.Fatalf("current = %s", got)
	}
	if got := who("--session", "alice@local"); got != "alice" {
		t.Fatalf("--session = %s", got)
	}
	h.fail(h.run("", "api", "/user", "--session", "nobody@local"), clierr.ExitUsage, "no session named")

	// In a project of local: the current session (carol@local2) is ignored,
	// and with two sessions in local the choice is ambiguous.
	h.projectIn("local")
	r := h.fail(h.run("", "api", "/user"), clierr.ExitUsage, "several sessions in environment local")
	if !strings.Contains(r.err, "sessions: alice@local, bob@local") {
		t.Fatalf("stderr %q", r.err)
	}
	h.fail(h.run("", "api", "/user", "--session", "carol@local2"), clierr.ExitUsage, "not in environment local")
	if got := who("--session", "bob@local"); got != "bob" {
		t.Fatalf("--session in project = %s", got)
	}
	h.ok(h.run("", "auth", "switch", "alice@local"))
	if got := who(); got != "alice" {
		t.Fatalf("current in project = %s", got)
	}
	h.ok(h.run("", "auth", "logout", "bob@local"))
	h.ok(h.run("", "auth", "switch", "carol@local2"))
	if got := who(); got != "alice" {
		t.Fatalf("only session in project = %s", got)
	}

	h.projectIn("local2")
	h.ok(h.run("", "auth", "logout", "carol@local2"))
	h.fail(h.run("", "api", "/user"), clierr.ExitAuth, "not signed in to environment local2")
}

func TestSwitchAndLogout(t *testing.T) {
	h := newHarness(t)
	h.backend.issue("tok-a", "1", "alice")
	h.backend.issue("tok-b", "2", "bob")
	h.ok(h.run("tok-a\n", "auth", "login", "--with-token", "--env", "local"))
	h.ok(h.run("tok-b\n", "auth", "login", "--with-token", "--env", "local2"))

	h.fail(h.run("", "auth", "switch"), clierr.ExitUsage, "missing session name")
	h.fail(h.run("", "auth", "switch", "x@local"), clierr.ExitUsage, "no session named x@local")
	r := h.ok(h.run("", "auth", "switch", "alice@local"))
	if r.out != "Switched to alice@local\n" {
		t.Fatalf("stdout %q", r.out)
	}

	r = h.ok(h.run("", "auth", "logout"))
	if r.out != "Signed out of alice@local\n" || !strings.Contains(r.err, "not revoked") {
		t.Fatalf("stdout %q stderr %q", r.out, r.err)
	}
	if _, ok := h.keyring.items["xb/1@local"]; ok {
		t.Fatal("credential kept after logout")
	}
	s := h.status()
	if len(s.Sessions) != 1 || s.Sessions[0].Current {
		t.Fatalf("status = %+v", s)
	}
	h.fail(h.run("", "auth", "logout"), clierr.ExitAuth, "no current session")
	h.fail(h.run("", "api", "/user"), clierr.ExitAuth, "no current session")
	h.ok(h.run("", "auth", "logout", "bob@local2"))
	h.fail(h.run("", "auth", "logout"), clierr.ExitAuth, "not signed in")

	// An environment with sessions cannot be removed.
	h.ok(h.run("tok-a\n", "auth", "login", "--with-token", "--env", "local"))
	h.fail(h.run("", "env", "remove", "local"), clierr.ExitError, "has sessions")
	h.ok(h.run("", "auth", "logout"))
	h.ok(h.run("", "env", "remove", "local"))
}

func TestEnvCommands(t *testing.T) {
	h := newHarness(t)
	h.fail(h.run("", "env", "add", "x"), clierr.ExitUsage, "--api-url is required")
	h.fail(h.run("", "env", "add", "staging", "--api-url", "https://x.example.com"), clierr.ExitError, "built in")
	h.fail(h.run("", "env", "add", "local", "--api-url", "https://x.example.com"), clierr.ExitError, "already exists")
	h.fail(h.run("", "env", "add", "x", "--api-url", "http://x.example.com"), clierr.ExitUsage, "must use https")
	h.fail(h.run("", "env", "add", "X", "--api-url", "https://x.example.com"), clierr.ExitUsage, "invalid environment name")
	h.ok(h.run("", "env", "add", "dev", "--api-url", "https://dev.example.com/", "--client-id", "abc"))
	h.ok(h.run("", "env", "add", "dev", "--api-url", "https://dev.example.com", "--client-id", "abc"))
	h.fail(h.run("", "env", "remove", "staging"), clierr.ExitError, "cannot be removed")
	h.fail(h.run("", "env", "remove", "nope"), clierr.ExitUsage, "unknown environment")
	h.fail(h.run("", "env", "list", "--bogus"), clierr.ExitUsage, "unknown flag")

	h.backend.issue("tok-a", "1", "alice")
	h.ok(h.run("tok-a\n", "auth", "login", "--with-token", "--env", "local"))
	r := h.ok(h.run("", "env", "list", "--json"))
	var out envListJSON
	if err := json.Unmarshal([]byte(r.out), &out); err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, e := range out.Environments {
		names = append(names, e.Name)
		if e.Sessions == nil {
			t.Errorf("%s: sessions is null", e.Name)
		}
	}
	if strings.Join(names, ",") != "xbuilder.com,x.qiniu.com,staging,local,local2,dev" {
		t.Fatalf("names = %v", names)
	}
	if out.Environments[3].Builtin || !out.Environments[2].Builtin || out.Environments[3].Sessions[0] != "alice@local" {
		t.Fatalf("list = %+v", out)
	}
	if out.Environments[5].APIURL != "https://dev.example.com" {
		t.Fatalf("dev = %+v", out.Environments[5])
	}
	r = h.ok(h.run("", "env", "list"))
	if !strings.Contains(r.out, "alice@local") || !strings.HasPrefix(r.out, "NAME") {
		t.Fatalf("list text:\n%s", r.out)
	}
}

func TestUsageErrors(t *testing.T) {
	h := newHarness(t)
	h.fail(h.run("", "nope"), clierr.ExitUsage, "unknown command")
	h.fail(h.run("", "auth", "nope"), clierr.ExitUsage, "unknown command")
	h.fail(h.run("", "auth", "status", "extra"), clierr.ExitUsage, "too many arguments")
	h.fail(h.run("", "api", "user"), clierr.ExitUsage, "must start with /")
	h.ok(h.run("", "auth"))
	r := h.ok(h.run("", "--help"))
	if strings.Contains(r.out, "api") {
		t.Fatalf("hidden api command listed:\n%s", r.out)
	}
}

// replaceEnvironment makes local point at another backend, as if it was
// removed and added again.
func (h *harness) replaceEnvironment(name, apiURL string) {
	h.t.Helper()
	err := h.dir.Update(context.Background(), func(c *config.Config) error {
		c.Environments = slices.DeleteFunc(c.Environments, func(e config.Environment) bool { return e.Name == name })
		c.Environments = append(c.Environments, config.Environment{Name: name, APIURL: apiURL})
		return nil
	})
	if err != nil {
		h.t.Fatal(err)
	}
}

func TestEnvironmentChangedDuringLogin(t *testing.T) {
	h := newHarness(t)
	h.backend.issue("tok-a", "1", "alice")

	// Changed while GET /user is in flight: caught before saving.
	h.backend.onUser = func() { h.replaceEnvironment("local", "https://other.example.com") }
	h.fail(h.run("tok-a\n", "auth", "login", "--with-token", "--env", "local"), clierr.ExitError, "removed or changed while signing in")
	if len(h.keyring.items) != 0 || len(h.status().Sessions) != 0 {
		t.Fatalf("keyring %v, status %+v", h.keyring.items, h.status())
	}
	h.backend.onUser = nil
	h.replaceEnvironment("local", h.backend.srv.URL)

	// Changed after the credential is saved: caught when committing the
	// session, and the new credential is removed.
	h.keyring.onSet = func() { h.replaceEnvironment("local", "https://other.example.com") }
	h.fail(h.run("tok-a\n", "auth", "login", "--with-token", "--env", "local"), clierr.ExitError, "removed or changed while signing in")
	h.keyring.onSet = nil
	if len(h.keyring.items) != 0 || len(h.status().Sessions) != 0 {
		t.Fatalf("keyring %v, status %+v", h.keyring.items, h.status())
	}
}

func TestFailedCommitRestoresPreviousCredential(t *testing.T) {
	h := newHarness(t)
	h.backend.issue("tok-1", "1", "alice")
	h.backend.issue("tok-2", "1", "alice")
	h.ok(h.run("tok-1\n", "auth", "login", "--with-token", "--env", "local"))

	h.keyring.onSet = func() { h.replaceEnvironment("local", "https://other.example.com") }
	h.fail(h.run("tok-2\n", "auth", "login", "--with-token", "--env", "local"), clierr.ExitError, "removed or changed")
	h.keyring.onSet = nil
	if got := h.keyring.items["xb/1@local"]; !strings.Contains(got, `"accessToken":"tok-1"`) {
		t.Fatalf("credential after failed sign-in: %s", got)
	}
}

func TestCredentialFromAnotherBackendIsNotSent(t *testing.T) {
	h := newHarness(t)
	h.backend.issue("tok-1", "1", "alice")
	h.ok(h.run("tok-1\n", "auth", "login", "--with-token", "--env", "local"))
	h.keyring.items["xb/1@local"] = `{"apiURL":"https://other.example.com","accessToken":"tok-1"}`
	hits := h.backend.hits
	h.fail(h.run("", "api", "/user"), clierr.ExitAuth, "issued by another backend")
	if h.backend.hits != hits {
		t.Fatal("the credential was sent")
	}
}

func TestRedirectIsNotFollowed(t *testing.T) {
	h := newHarness(t)
	var leaked []string
	var mu sync.Mutex
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		leaked = append(leaked, r.Header.Get("Authorization"))
		mu.Unlock()
	}))
	defer other.Close()
	h.backend.redirectTo = other.URL + "/user"
	h.backend.issue("tok-1", "1", "alice")
	h.ok(h.run("tok-1\n", "auth", "login", "--with-token", "--env", "local"))
	h.fail(h.run("", "api", "/redirect"), clierr.ExitError, "HTTP 302")
	if len(leaked) != 0 {
		t.Fatalf("redirect followed: %v", leaked)
	}
}

func TestUnreadableProjectConfig(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs Unix permissions")
	}
	h := newHarness(t)
	h.backend.issue("tok-a", "1", "alice")
	h.ok(h.run("tok-a\n", "auth", "login", "--with-token", "--env", "local2"))
	h.projectIn("local")
	path := filepath.Join(h.wd, ".xb", "config.json")
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(path, 0o644)
	hits := h.backend.hits
	h.fail(h.run("tok-a\n", "auth", "login", "--with-token"), clierr.ExitError, "could not read the project configuration")
	h.fail(h.run("", "api", "/user"), clierr.ExitError, "could not read the project configuration")
	if h.backend.hits != hits {
		t.Fatal("a request was sent")
	}
}

func TestExpireLeavesRecoveredCredential(t *testing.T) {
	h := newHarness(t)
	h.backend.issue("tok-1", "1", "alice")
	h.ok(h.run("tok-1\n", "auth", "login", "--with-token", "--env", "local"))
	a := &App{Dir: h.dir, Store: &credential.Store{Dir: h.dir.CredentialsDir(), Service: credential.Service, Keyring: h.keyring}}
	c, _ := h.dir.Load()

	// Found missing, but present again by the time the lock is held.
	if err := a.expire(context.Background(), c.Sessions[0], ""); !strings.Contains(err.Error(), "signed in again") {
		t.Fatalf("expire = %v", err)
	}
	// The credential cannot be read under the lock: nothing is deleted.
	h.keyring.err = errors.New("locked")
	if err := a.expire(context.Background(), c.Sessions[0], "tok-1"); clierr.Code(err) == clierr.ExitAuth {
		t.Fatalf("expire = %v", err)
	}
	h.keyring.err = nil
	if s := h.status(); !s.Sessions[0].SignedIn || len(h.keyring.items) != 1 {
		t.Fatalf("status %+v, keyring %v", s, h.keyring.items)
	}
}

func TestLogoutRemovesLeftoverKeyringEntry(t *testing.T) {
	h := newHarness(t)
	h.backend.issue("tok-1", "1", "alice")
	h.keyring.err = errors.New("timed out")
	h.ok(h.run("tok-1\n", "auth", "login", "--with-token", "--env", "local"))
	h.keyring.err = nil
	// A keyring write that completed after it timed out.
	h.keyring.items["xb/1@local"] = `{"accessToken":"tok-1"}`
	h.ok(h.run("", "auth", "logout"))
	if len(h.keyring.items) != 0 {
		t.Fatalf("keyring entry left: %v", h.keyring.items)
	}
	if _, err := os.Stat(filepath.Join(h.dir.CredentialsDir(), "1@local")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("credential file left: %v", err)
	}
}
