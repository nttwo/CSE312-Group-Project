package main

import (
	"net/http/httptest"
	"testing"
)

// useAllowedOrigins sets the allow-list for one test and restores the old one afterwards.
func useAllowedOrigins(t *testing.T, list string) {
	t.Helper()
	old := allowedOrigins
	t.Cleanup(func() { allowedOrigins = old })
	if list == "" {
		allowedOrigins = nil
		return
	}
	set, err := parseAllowedOrigins(list)
	if err != nil {
		t.Fatal(err)
	}
	allowedOrigins = set
}

func TestValidOriginWithAllowList(t *testing.T) {
	useAllowedOrigins(t, "http://localhost:8080, https://cse312.peterlilley.dev")

	cases := []struct {
		origin string
		want   bool
	}{
		{"http://localhost:8080", true},
		{"https://cse312.peterlilley.dev", true},
		{"HTTP://LOCALHOST:8080", true},          // case doesn't matter
		{"http://localhost:8080/", true},         // a trailing slash doesn't matter
		{"http://localhost:5000", false},         // same site, other port (the lecture's same-site attack)
		{"http://cse312.peterlilley.dev", false}, // right host, wrong scheme
		{"https://evil.com", false},
		{"https://cse312.peterlilley.dev.evil.com", false}, // lookalike host
		{"null", false},                                    // sandboxed or file:// pages send "null"
		{"", false},                                        // no Origin header at all
		{"ws://localhost:8080", false},                     // not a page origin
	}
	for _, c := range cases {
		r := httptest.NewRequest("GET", "http://localhost:8080/ws", nil)
		if c.origin != "" {
			r.Header.Set("Origin", c.origin)
		}
		if got := validOrigin(r); got != c.want {
			t.Errorf("Origin %q: validOrigin = %v, want %v", c.origin, got, c.want)
		}
	}
}

// With an allow-list, the Host header no longer matters: a request whose Host was changed
// to match the attacker's page is still rejected.
func TestValidOriginAllowListIgnoresHost(t *testing.T) {
	useAllowedOrigins(t, "http://localhost:8080")

	r := httptest.NewRequest("GET", "http://evil.com/ws", nil) // Host: evil.com
	r.Header.Set("Origin", "http://evil.com")
	if validOrigin(r) {
		t.Fatal("an origin outside the allow-list was accepted because it matched Host")
	}
}

// Without PUBLIC_ORIGIN, the old rule still applies: Origin's host must equal Host.
func TestValidOriginFallbackWithoutAllowList(t *testing.T) {
	useAllowedOrigins(t, "")

	cases := []struct {
		host, origin, proto string
		want                bool
	}{
		{"localhost:8080", "http://localhost:8080", "", true},
		{"localhost:8080", "http://localhost:5000", "", false},
		{"localhost:8080", "https://evil.com", "", false},
		{"example.com", "http://example.com", "https", false}, // https site, http page
		{"example.com", "https://example.com", "https", true},
		{"localhost:8080", "", "", false},
	}
	for _, c := range cases {
		r := httptest.NewRequest("GET", "http://"+c.host+"/ws", nil)
		if c.origin != "" {
			r.Header.Set("Origin", c.origin)
		}
		if c.proto != "" {
			r.Header.Set("X-Forwarded-Proto", c.proto)
		}
		if got := validOrigin(r); got != c.want {
			t.Errorf("Host %q Origin %q proto %q: validOrigin = %v, want %v", c.host, c.origin, c.proto, got, c.want)
		}
	}
}

func TestParseAllowedOrigins(t *testing.T) {
	good := map[string][]string{
		"http://localhost:8080":                                {"http://localhost:8080"},
		" https://Example.com/ , http://localhost:8080 ,":      {"https://example.com", "http://localhost:8080"},
		"http://localhost:8080,https://cse312.peterlilley.dev": {"http://localhost:8080", "https://cse312.peterlilley.dev"},
	}
	for in, want := range good {
		set, err := parseAllowedOrigins(in)
		if err != nil {
			t.Errorf("parseAllowedOrigins(%q) error: %v", in, err)
			continue
		}
		if len(set) != len(want) {
			t.Errorf("parseAllowedOrigins(%q) = %v, want %v", in, set, want)
		}
		for _, o := range want {
			if !set[o] {
				t.Errorf("parseAllowedOrigins(%q) is missing %q", in, o)
			}
		}
	}

	bad := []string{
		"localhost:8080",              // no scheme
		"https://example.com/game",    // has a path
		"ftp://example.com",           // not http(s)
		"https://",                    // no host
		"https://user@example.com",    // has a username
		",",                           // nothing listed
		"http://localhost:8080, oops", // one bad entry spoils the list
	}
	for _, in := range bad {
		if _, err := parseAllowedOrigins(in); err == nil {
			t.Errorf("parseAllowedOrigins(%q) should be an error", in)
		}
	}
}
