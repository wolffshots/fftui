package model

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// Token persistence: the arb_auth_token is cached on disk between runs so an
// account does not have to log in at every launch. fftui reuses the cached
// token until the API rejects it. A rejected token is caught by the 401
// re-mint path, and a token the server refreshes is saved again.
//
// The website session cookies (see session.go) are cached beside it.

type cachedToken struct {
	Token   string `json:"token"`
	SavedAt int64  `json:"saved_at"` // unix seconds
}

// tokenCacheFile returns a per-account cache path under the user's cache dir, or
// "" when it can't be determined (caching is then a no-op). Keyed by a hash of
// the username so the email is never written into the path. A run without a
// username (a pasted token or session only) uses the "default" key.
func tokenCacheFile(username string) string { return cacheFile("token", username) }

// sessionCacheFile is the cache path for the website session cookies.
func sessionCacheFile(username string) string { return cacheFile("session", username) }

func cacheFile(kind, username string) string {
	if username == "" {
		username = "default"
	}
	dir, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	sum := sha256.Sum256([]byte(username))
	return filepath.Join(dir, "fftui", kind+"-"+hex.EncodeToString(sum[:])[:16]+".json")
}

// loadToken returns a cached value from path. ok is false on any miss
// (missing, unreadable, malformed). Age is not checked: the server decides
// when a token or session is no longer valid.
func loadToken(path string) (token string, ok bool) {
	if path == "" {
		return "", false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	var c cachedToken
	if err := json.Unmarshal(raw, &c); err != nil || c.Token == "" {
		return "", false
	}
	return c.Token, true
}

// saveToken writes token to path (creating the dir, 0600). Best-effort: caching
// failures never block login.
func saveToken(path, token string, now time.Time) {
	if path == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	if raw, err := json.Marshal(cachedToken{Token: token, SavedAt: now.Unix()}); err == nil {
		_ = os.WriteFile(path, raw, 0o600)
	}
}

// clearToken removes a cached token, best-effort.
func clearToken(path string) {
	if path != "" {
		_ = os.Remove(path)
	}
}

// loadSession and saveSession store the website session cookies. They use the
// same file format as the token cache.
func loadSession(path string) (string, bool) { return loadToken(path) }

func saveSession(path, cookies string) { saveToken(path, cookies, time.Now()) }
