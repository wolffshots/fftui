package model

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func isolateCache(t *testing.T) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("LocalAppData", t.TempDir())
}

// TestRefreshedTokenIsKept: a data response with X-Refreshed-Auth-Token
// replaces the token in memory and in the cache.
func TestRefreshedTokenIsKept(t *testing.T) {
	isolateCache(t)
	data := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Token old" {
			w.Header().Set(refreshedTokenHeader, "new")
		}
		w.Write([]byte(`[]`))
	}))
	defer data.Close()

	s := &LiveSource{Token: "old", BaseURL: data.URL, Client: &http.Client{Timeout: 5 * time.Second}}
	if _, err := s.authGet(context.Background(), "/api/x/"); err != nil {
		t.Fatal(err)
	}
	if s.Token != "new" {
		t.Fatalf("token = %q, want new", s.Token)
	}
	if tok, ok := loadToken(tokenCacheFile("")); !ok || tok != "new" {
		t.Fatalf("cached token = %q ok=%v, want new", tok, ok)
	}
}

// TestSessionMintOn401: an expired token is replaced from the website session
// with no login POST, and the request is retried.
func TestSessionMintOn401(t *testing.T) {
	isolateCache(t)
	var loginPosts, regenPosts int
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case csrfPath:
			http.SetCookie(w, &http.Cookie{Name: "csrftoken", Value: "c", Path: "/"})
			w.Write([]byte(`{"csrf_token":"c"}`))
		case regenerateArbOTPPath:
			regenPosts++
			if ck, err := r.Cookie("sessionid"); err != nil || ck.Value != "s1" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if r.Header.Get("X-CSRFToken") != "c" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "sessionid", Value: "s1", Path: "/"})
			w.Write([]byte(`{"arb_errors":[],"arb_otp_code":"otp","arb_auth_token":"minted"}`))
		case loginPath:
			loginPosts++
			w.WriteHeader(http.StatusForbidden)
		}
	}))
	defer auth.Close()
	data := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Token minted" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Write([]byte(`[]`))
	}))
	defer data.Close()

	s := &LiveSource{Token: "expired", Session: "sessionid=s1", BaseURL: data.URL, AuthURL: auth.URL,
		Client: &http.Client{Timeout: 5 * time.Second}, Username: "u", Password: "p"}
	if _, err := s.authGet(context.Background(), "/api/x/"); err != nil {
		t.Fatal(err)
	}
	if s.Token != "minted" || regenPosts != 1 || loginPosts != 0 {
		t.Fatalf("token=%q regen=%d login=%d, want minted/1/0", s.Token, regenPosts, loginPosts)
	}
	if c, ok := loadSession(sessionCacheFile("u")); !ok || !strings.Contains(c, "sessionid=s1") {
		t.Fatalf("session cache = %q ok=%v", c, ok)
	}
}

// TestSessionMintViaOTPCode: when the response has only the one-time code,
// fftui trades it on the data host.
func TestSessionMintViaOTPCode(t *testing.T) {
	isolateCache(t)
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case csrfPath:
			w.Write([]byte(`{"csrf_token":"c"}`))
		case regenerateArbOTPPath:
			w.Write([]byte(`{"arb_errors":[],"arb_otp_code":"otp"}`))
		}
	}))
	defer auth.Close()
	data := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == validateLoginOTPPath {
			var b struct {
				OTPCode string `json:"otp_code"`
			}
			json.NewDecoder(r.Body).Decode(&b)
			if b.OTPCode == "otp" {
				w.Write([]byte(`{"auth_token":"traded"}`))
				return
			}
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer data.Close()

	s := &LiveSource{Session: "s1", BaseURL: data.URL, AuthURL: auth.URL, Client: &http.Client{Timeout: 5 * time.Second}}
	tok, err := s.mintFromSession(context.Background())
	if err != nil || tok != "traded" {
		t.Fatalf("tok=%q err=%v, want traded", tok, err)
	}
}

// TestDeadSessionNeedsBrowser: a rejected session is dropped, and with no
// credentials the caller gets ErrNeedBrowserLogin to prompt the user.
func TestDeadSessionNeedsBrowser(t *testing.T) {
	isolateCache(t)
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == csrfPath {
			w.Write([]byte(`{"csrf_token":"c"}`))
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer auth.Close()
	data := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer data.Close()

	s := &LiveSource{Token: "expired", BaseURL: data.URL, AuthURL: auth.URL, Client: &http.Client{Timeout: 5 * time.Second}}
	s.SetSession("sessionid=dead")
	if _, err := s.authGet(context.Background(), "/api/x/"); !errors.Is(err, ErrNeedBrowserLogin) {
		t.Fatalf("err = %v, want ErrNeedBrowserLogin", err)
	}
	if s.Session != "" {
		t.Error("dead session should be dropped")
	}
	if _, ok := loadSession(sessionCacheFile("")); ok {
		t.Error("dead session should be removed from the cache")
	}
}

// TestLoginSendsRememberMe: the login POST asks for a long session.
func TestLoginSendsRememberMe(t *testing.T) {
	isolateCache(t)
	var got map[string]any
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case csrfPath:
			w.Write([]byte(`{"csrf_token":"c"}`))
		case loginPath:
			json.NewDecoder(r.Body).Decode(&got)
			http.SetCookie(w, &http.Cookie{Name: "sessionid", Value: "fresh", Path: "/"})
			w.Write([]byte(`{"arb_auth_token":"t"}`))
		}
	}))
	defer auth.Close()

	s := &LiveSource{AuthURL: auth.URL, BaseURL: auth.URL, Client: &http.Client{Timeout: 5 * time.Second}, Username: "u", Password: "p"}
	if err := s.mint(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got["remember_me"] != true {
		t.Fatalf("remember_me = %v, want true", got["remember_me"])
	}
	if !strings.Contains(s.Session, "sessionid=fresh") {
		t.Fatalf("session = %q, want the login's sessionid", s.Session)
	}
}

func TestNormalizeSession(t *testing.T) {
	cases := map[string]string{
		"":                                 "",
		" abc ":                            "sessionid=abc",
		"Cookie: sessionid=a; csrftoken=b": "sessionid=a; csrftoken=b",
	}
	for in, want := range cases {
		if got := normalizeSession(in); got != want {
			t.Errorf("normalizeSession(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestSessionMintSendsOneCSRFCookie: the pasted session has an old csrftoken
// and the CSRF GET sets a new one for the parent domain. The regenerate POST
// must carry exactly one csrftoken, the new one, and the matching header.
func TestSessionMintSendsOneCSRFCookie(t *testing.T) {
	isolateCache(t)
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case csrfPath:
			http.SetCookie(w, &http.Cookie{Name: "csrftoken", Value: "new", Path: "/", Domain: ".futureforex.co.za"})
			w.Write([]byte(`{"csrf_token":"new"}`))
		case regenerateArbOTPPath:
			var csrf []string
			for _, c := range r.Cookies() {
				if c.Name == "csrftoken" {
					csrf = append(csrf, c.Value)
				}
			}
			if len(csrf) != 1 || csrf[0] != "new" || r.Header.Get("X-CSRFToken") != "new" {
				t.Logf("csrftoken cookies = %v, header = %q", csrf, r.Header.Get("X-CSRFToken"))
				w.WriteHeader(http.StatusForbidden)
				return
			}
			w.Write([]byte(`{"arb_errors":[],"arb_auth_token":"minted"}`))
		}
	}))
	defer auth.Close()

	s := &LiveSource{Session: "sessionid=s1; csrftoken=old", BaseURL: auth.URL, AuthURL: auth.URL,
		Client: &http.Client{Timeout: 5 * time.Second}}
	tok, err := s.mintFromSession(context.Background())
	if err != nil || tok != "minted" {
		t.Fatalf("tok=%q err=%v, want minted", tok, err)
	}
	if s.Session != "sessionid=s1; csrftoken=new" {
		t.Fatalf("session = %q, want the new csrftoken kept", s.Session)
	}
}
