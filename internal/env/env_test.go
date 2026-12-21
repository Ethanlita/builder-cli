package env

import "testing"

func TestValidateName(t *testing.T) {
	for _, tt := range []struct {
		name string
		ok   bool
	}{
		{"staging", true},
		{"x.qiniu.com", true},
		{"dev_2-a", true},
		{"0local", true},
		{"", false},
		{"Staging", false},
		{".hidden", false},
		{"-x", false},
		{"a/b", false},
		{"a@b", false},
		{"a b", false},
		{"dev.", false},
		{"dev-", false},
		{"a", true},
	} {
		if err := ValidateName(tt.name); (err == nil) != tt.ok {
			t.Errorf("ValidateName(%q) = %v, want ok=%v", tt.name, err, tt.ok)
		}
	}
}

func TestNormalizeAPIURL(t *testing.T) {
	for _, tt := range []struct {
		in, want string
		ok       bool
	}{
		{"https://api.example.com", "https://api.example.com", true},
		{"https://api.example.com/", "https://api.example.com", true},
		{"https://api.example.com/base/", "https://api.example.com/base", true},
		{"http://127.0.0.1:8080", "http://127.0.0.1:8080", true},
		{"http://[::1]:8080/", "http://[::1]:8080", true},
		{"http://localhost", "http://localhost", true},
		{"http://example.com", "", false},
		{"http://127.0.0.2", "", false},
		{"http://localhost.example.com", "", false},
		{"ftp://example.com", "", false},
		{"example.com", "", false},
		{"https://", "", false},
		{"https://example.com?x=1", "", false},
		{"https://example.com#x", "", false},
		{"https://u:p@example.com", "", false},
	} {
		got, err := NormalizeAPIURL(tt.in)
		if (err == nil) != tt.ok || got != tt.want {
			t.Errorf("NormalizeAPIURL(%q) = %q, %v; want %q, ok=%v", tt.in, got, err, tt.want, tt.ok)
		}
	}
}

func TestLookup(t *testing.T) {
	user := []Environment{{Name: "local", APIURL: "http://127.0.0.1:8080"}}
	if e, ok := Lookup(user, "staging"); !ok || !e.Builtin || e.ClientID == "" {
		t.Errorf("Lookup(staging) = %+v, %v", e, ok)
	}
	if e, ok := Lookup(user, "local"); !ok || e.Builtin {
		t.Errorf("Lookup(local) = %+v, %v", e, ok)
	}
	if _, ok := Lookup(user, "missing"); ok {
		t.Error("Lookup(missing) found an environment")
	}
	for _, e := range Builtins() {
		if err := ValidateName(e.Name); err != nil {
			t.Errorf("built-in name: %v", err)
		}
		if _, err := NormalizeAPIURL(e.APIURL); err != nil {
			t.Errorf("built-in API URL: %v", err)
		}
	}
}
