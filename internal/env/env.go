// Package env defines XBuilder environments: the built-in ones and the rules
// for environments that users add.
package env

import (
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"
)

// Environment is an independent XBuilder deployment.
type Environment struct {
	Name     string
	APIURL   string
	ClientID string
	Builtin  bool
}

var builtins = []Environment{
	{Name: "xbuilder.com", APIURL: "https://api.xbuilder.com", Builtin: true},
	{Name: "x.qiniu.com", APIURL: "https://xbuilder-api.qiniu.com", Builtin: true},
	{Name: "staging", APIURL: "https://goplus-builder-api.qiniu.io", ClientID: "gG3y-EFitDAw292NrUjQMQ", Builtin: true},
}

// Builtins returns the built-in environments.
func Builtins() []Environment {
	return append([]Environment(nil), builtins...)
}

// All returns the built-in environments followed by user.
func All(user []Environment) []Environment {
	return append(Builtins(), user...)
}

// Lookup finds the environment named name among the built-in environments
// and user.
func Lookup(user []Environment, name string) (Environment, bool) {
	for _, e := range All(user) {
		if e.Name == name {
			return e, true
		}
	}
	return Environment{}, false
}

// Names returns the names of envs.
func Names(envs []Environment) []string {
	names := make([]string, len(envs))
	for i, e := range envs {
		names[i] = e.Name
	}
	return names
}

var nameRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9._-]*[a-z0-9])?$`)

// ValidateName reports whether name is a valid environment name.
func ValidateName(name string) error {
	if !nameRE.MatchString(name) {
		return fmt.Errorf("invalid environment name %q: use lowercase letters, digits, '.', '_' and '-', starting and ending with a letter or digit", name)
	}
	return nil
}

// NormalizeAPIURL validates s as a backend address and returns it without a
// trailing slash. It must use https, except that http is allowed for
// 127.0.0.1, [::1] and localhost.
func NormalizeAPIURL(s string) (string, error) {
	u, err := url.Parse(s)
	if err != nil {
		return "", fmt.Errorf("invalid API URL %q: %w", s, err)
	}
	if u.Host == "" || u.Opaque != "" {
		return "", fmt.Errorf("invalid API URL %q: missing host", s)
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("invalid API URL %q: must not contain user info, query or fragment", s)
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !isLoopbackHost(u.Hostname()) {
			return "", fmt.Errorf("invalid API URL %q: must use https unless the host is 127.0.0.1, [::1] or localhost", s)
		}
	default:
		return "", fmt.Errorf("invalid API URL %q: must use https", s)
	}
	return strings.TrimRight(u.String(), "/"), nil
}

func isLoopbackHost(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && (ip.Equal(net.IPv4(127, 0, 0, 1)) || ip.Equal(net.IPv6loopback))
}
