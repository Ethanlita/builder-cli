package session

import (
	"strings"
	"testing"

	"github.com/goplus/builder-cli/internal/clierr"
	"github.com/goplus/builder-cli/internal/config"
)

func sess(envName, id, username string) config.Session {
	return config.Session{Environment: envName, UserID: id, Username: username, Name: Name(username, envName), Method: config.MethodToken, Storage: config.StorageKeychain}
}

func TestUpsertNewAndUpdate(t *testing.T) {
	c := &config.Config{}
	s, renames := Upsert(c, sess("staging", "1", "alice"))
	if s.Name != "alice@staging" || len(renames) != 0 || len(c.Sessions) != 1 {
		t.Fatalf("got %+v %v %+v", s, renames, c.Sessions)
	}
	if cur, ok := c.Current(); !ok || cur.UserID != "1" {
		t.Fatalf("current = %+v", cur)
	}

	// The same user signs in again after renaming: the session is updated,
	// not duplicated.
	c.Sessions[0].Expired = true
	s, _ = Upsert(c, sess("staging", "1", "alice2"))
	if s.Name != "alice2@staging" || len(c.Sessions) != 1 || c.Sessions[0].Expired {
		t.Fatalf("got %+v %+v", s, c.Sessions)
	}
}

func TestUpsertNameCollision(t *testing.T) {
	c := &config.Config{Sessions: []config.Session{
		sess("staging", "1", "alice"),
		sess("prod", "9", "bob"),
	}}
	// User 2 now owns the username "alice" in staging.
	s, renames := Upsert(c, sess("staging", "2", "alice"))
	if s.Name != "alice@staging" {
		t.Fatalf("name = %s", s.Name)
	}
	if len(renames) != 1 || renames[0] != (Rename{From: "alice@staging", To: "id:1@staging"}) {
		t.Fatalf("renames = %v", renames)
	}
	old, _ := c.Session(config.SessionKey{Environment: "staging", UserID: "1"})
	if old.Name != "id:1@staging" {
		t.Fatalf("old name = %s", old.Name)
	}
	// User 1 signs in again and gets its real name back.
	s, renames = Upsert(c, sess("staging", "1", "carol"))
	if s.Name != "carol@staging" || len(renames) != 0 {
		t.Fatalf("got %+v %v", s, renames)
	}
	// The same username in another environment does not collide.
	_, renames = Upsert(c, sess("prod", "5", "alice"))
	if len(renames) != 0 {
		t.Fatalf("renames across environments: %v", renames)
	}
}

func TestResolve(t *testing.T) {
	a1 := sess("staging", "1", "alice")
	b2 := sess("staging", "2", "bob")
	c3 := sess("prod", "3", "carol")
	key := func(s config.Session) *config.SessionKey { k := s.Key(); return &k }

	for _, tt := range []struct {
		name     string
		sessions []config.Session
		current  *config.SessionKey
		opts     Options
		want     string
		wantCode clierr.ExitCode
		wantMsg  string
	}{
		{name: "current", sessions: []config.Session{a1, c3}, current: key(c3), want: "carol@prod"},
		{name: "no sessions", wantCode: clierr.ExitAuth, wantMsg: "not signed in"},
		{name: "no current", sessions: []config.Session{a1}, wantCode: clierr.ExitAuth, wantMsg: "no current session"},
		{name: "flag", sessions: []config.Session{a1, c3}, current: key(c3), opts: Options{Flag: "alice@staging"}, want: "alice@staging"},
		{name: "flag unknown", sessions: []config.Session{a1}, opts: Options{Flag: "x@staging"}, wantCode: clierr.ExitUsage, wantMsg: "no session named"},
		{name: "flag in project", sessions: []config.Session{a1, c3}, opts: Options{Flag: "alice@staging", ProjectEnv: "staging"}, want: "alice@staging"},
		{name: "flag across environments in project", sessions: []config.Session{a1, c3}, current: key(a1), opts: Options{Flag: "carol@prod", ProjectEnv: "staging"}, wantCode: clierr.ExitUsage, wantMsg: "not in environment staging"},
		{name: "project uses current", sessions: []config.Session{a1, b2}, current: key(b2), opts: Options{ProjectEnv: "staging"}, want: "bob@staging"},
		{name: "project ignores current elsewhere", sessions: []config.Session{a1, c3}, current: key(c3), opts: Options{ProjectEnv: "staging"}, want: "alice@staging"},
		{name: "project several sessions", sessions: []config.Session{a1, b2, c3}, current: key(c3), opts: Options{ProjectEnv: "staging"}, wantCode: clierr.ExitUsage, wantMsg: "several sessions"},
		{name: "project no session", sessions: []config.Session{c3}, current: key(c3), opts: Options{ProjectEnv: "staging"}, wantCode: clierr.ExitAuth, wantMsg: "not signed in to environment staging"},
		{name: "dangling current", sessions: []config.Session{a1}, current: &config.SessionKey{Environment: "staging", UserID: "404"}, wantCode: clierr.ExitAuth, wantMsg: "no current session"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := &config.Config{Sessions: tt.sessions, CurrentSession: tt.current}
			s, err := Resolve(c, tt.opts)
			if tt.want != "" {
				if err != nil || s.Name != tt.want {
					t.Fatalf("Resolve = %v, %v; want %s", s, err, tt.want)
				}
				return
			}
			if err == nil {
				t.Fatalf("Resolve = %s, want error", s.Name)
			}
			if clierr.Code(err) != tt.wantCode || !strings.Contains(err.Error(), tt.wantMsg) {
				t.Fatalf("err = %v (code %d); want code %d containing %q", err, clierr.Code(err), tt.wantCode, tt.wantMsg)
			}
		})
	}
}

func TestLoginCommand(t *testing.T) {
	if got := LoginCommand("staging", config.MethodBrowser); got != "xb auth login --env staging" {
		t.Error(got)
	}
	if got := LoginCommand("staging", config.MethodToken); got != "xb auth login --with-token --env staging" {
		t.Error(got)
	}
}

func TestUpsertNumericUsername(t *testing.T) {
	// User 42 loses "alice" to user 7, then user 9 signs in with the
	// username "42". Names stay unique.
	c := &config.Config{}
	Upsert(c, sess("staging", "42", "alice"))
	Upsert(c, sess("staging", "7", "alice"))
	Upsert(c, sess("staging", "9", "42"))
	seen := map[string]bool{}
	for _, s := range c.Sessions {
		if seen[s.Name] {
			t.Fatalf("duplicate name %s in %+v", s.Name, c.Sessions)
		}
		seen[s.Name] = true
	}
	if s, _ := c.SessionByName("42@staging"); s.UserID != "9" {
		t.Fatalf("42@staging = %+v", s)
	}
	if s, _ := c.SessionByName("id:42@staging"); s.UserID != "42" {
		t.Fatalf("id:42@staging = %+v", s)
	}
}
