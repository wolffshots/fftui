package model

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTokenCacheRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token.json")
	now := time.Unix(1_000_000, 0)

	if _, ok := loadToken(path); ok {
		t.Fatal("expected miss for absent file")
	}

	saveToken(path, "tok_abc", now)
	if tok, ok := loadToken(path); !ok || tok != "tok_abc" {
		t.Fatalf("load: tok=%q ok=%v", tok, ok)
	}

	clearToken(path)
	if _, ok := loadToken(path); ok {
		t.Error("expected miss after clear")
	}

	// Empty path (no cache dir) must be a safe no-op.
	saveToken("", "x", now)
	if _, ok := loadToken(""); ok {
		t.Error("empty path should miss")
	}
	clearToken("")
}

func TestTokenCacheFilePerAccount(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	a, b := tokenCacheFile("alice@example.com"), tokenCacheFile("bob@example.com")
	if a == "" || b == "" {
		t.Skip("no user cache dir in this environment")
	}
	if a == b {
		t.Error("different accounts should map to different cache files")
	}
	if strings.Contains(a, "alice@example.com") {
		t.Error("cache path should not contain the raw username")
	}
	if d := tokenCacheFile(""); d == "" || d == a {
		t.Error("empty username should use its own default cache file")
	}
	if sessionCacheFile("alice@example.com") == a {
		t.Error("session and token should not share a cache file")
	}
}
