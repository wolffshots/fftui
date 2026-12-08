package model

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Token renewal without a fresh login. The website logs in once behind a
// Cloudflare Turnstile check that fftui cannot pass, so fftui keeps what that
// login produced alive instead:
//
//  1. Sliding refresh. Data responses from srv can carry a new token in the
//     X-Refreshed-Auth-Token header. The website stores it on every response.
//     rawGet does the same, so a token stays valid while fftui keeps polling.
//
//  2. Session mint. The login also opens a cookie session on the auth host
//     (main). With that session the website mints a new arb token:
//
//     POST {auth}/api/auth/regenerate-arb-otp/  -> {"arb_otp_code", "arb_auth_token"?}
//     POST {data}/api/validate-login-otp/       {"otp_code"} -> {"auth_token"}
//
//     Neither call has a Turnstile check. fftui keeps the session cookies (from
//     its own login, or pasted from a browser) and uses them when a token is
//     rejected.
const (
	refreshedTokenHeader = "X-Refreshed-Auth-Token"
	regenerateArbOTPPath = "/api/auth/regenerate-arb-otp/"
	validateLoginOTPPath = "/api/validate-login-otp/"
)

// ErrNoSession marks a session mint that cannot work: there is no session, or
// the auth host rejected it. The caller can then fall back to a login.
var ErrNoSession = errors.New("no valid website session")

// SetSession stores cookies the user copied from a logged-in browser. It takes
// a Cookie header ("sessionid=...; csrftoken=...") or a bare sessionid value.
func (s *LiveSource) SetSession(cookies string) {
	cookies = normalizeSession(cookies)
	if cookies == "" {
		return
	}
	s.Session = cookies
	s.otpErr = nil
	saveSession(sessionCacheFile(s.Username), cookies)
}

// normalizeSession trims a pasted value. A value without "=" is taken as the
// sessionid cookie value.
func normalizeSession(v string) string {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(v, "Cookie:")
	v = strings.TrimSpace(v)
	if v != "" && !strings.Contains(v, "=") {
		v = "sessionid=" + v
	}
	return v
}

// mintFromSession gets a new arb token from the website session. It returns
// ErrNoSession when there is no session or the auth host rejects it.
func (s *LiveSource) mintFromSession(ctx context.Context) (string, error) {
	if s.Session == "" {
		return "", ErrNoSession
	}
	jar := &nameJar{}
	jar.SetCookies(nil, parseCookieHeader(s.Session))
	client := &http.Client{Timeout: s.timeout(), Jar: jar}

	// A fresh CSRF token for the POST. The GET also sets the csrftoken cookie
	// when the pasted cookies did not have one.
	csrf, err := s.fetchCSRF(ctx, client)
	if err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.AuthURL+regenerateArbOTPPath, nil)
	if err != nil {
		return "", err
	}
	s.setBrowserHeaders(req)
	req.Header.Set("X-CSRFToken", csrf)
	if s.Token != "" {
		req.Header.Set("X-ARB-Auth-Token", strings.TrimSpace(strings.TrimPrefix(s.Token, "Token ")))
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("regenerate arb otp: %w", err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		s.dropSession()
		body := strings.TrimSpace(string(raw))
		if len(body) > 200 {
			body = body[:200]
		}
		return "", fmt.Errorf("%w (%s: %s)", ErrNoSession, resp.Status, body)
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("regenerate arb otp %s: %s", resp.Status, strings.TrimSpace(string(raw)))
	}
	var regen struct {
		ArbErrors []struct {
			ErrorMessage string `json:"error_message"`
			ErrorType    string `json:"error_type"`
		} `json:"arb_errors"`
		ArbOTPCode   string `json:"arb_otp_code"`
		ArbAuthToken string `json:"arb_auth_token"`
	}
	if err := json.Unmarshal(raw, &regen); err != nil {
		return "", fmt.Errorf("decode regenerate arb otp: %s", strings.TrimSpace(string(raw)))
	}
	if len(regen.ArbErrors) > 0 {
		e := regen.ArbErrors[0]
		return "", fmt.Errorf("regenerate arb otp: %s (%s)", e.ErrorMessage, e.ErrorType)
	}

	// The auth host can rotate the session cookie. Keep the newest one.
	s.keepSession(jar.Cookies(nil))

	// The response carries the new token. It also carries a one-time code
	// that the website trades for the same token. Use the code only when the
	// token is missing.
	if regen.ArbAuthToken != "" {
		return regen.ArbAuthToken, nil
	}
	if regen.ArbOTPCode != "" {
		return s.validateLoginOTP(ctx, regen.ArbOTPCode)
	}
	return "", fmt.Errorf("regenerate arb otp: no token or code in response")
}

// validateLoginOTP trades a one-time arb code for an arb token on the data host.
func (s *LiveSource) validateLoginOTP(ctx context.Context, code string) (string, error) {
	body, _ := json.Marshal(map[string]string{"otp_code": code})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.BaseURL+validateLoginOTPPath, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	s.setBrowserHeaders(req)
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.httpClient().Do(req)
	if err != nil {
		return "", fmt.Errorf("validate login otp: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("validate login otp %s: %s", resp.Status, strings.TrimSpace(string(raw)))
	}
	var out struct {
		AuthToken string `json:"auth_token"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.AuthToken == "" {
		return "", fmt.Errorf("validate login otp: no auth_token in %s", strings.TrimSpace(string(raw)))
	}
	return out.AuthToken, nil
}

// keepSession stores the auth host cookies as the session, if there are any.
func (s *LiveSource) keepSession(cookies []*http.Cookie) {
	if len(cookies) == 0 {
		return
	}
	parts := make([]string, 0, len(cookies))
	for _, c := range cookies {
		parts = append(parts, c.Name+"="+c.Value)
	}
	s.Session = strings.Join(parts, "; ")
	saveSession(sessionCacheFile(s.Username), s.Session)
}

func (s *LiveSource) dropSession() {
	s.Session = ""
	clearToken(sessionCacheFile(s.Username))
}

// nameJar keeps one cookie per name, in the order first seen. It ignores
// domain and path. A pasted session holds host-only cookies, and the auth host
// can set the same name again for the parent domain. A standard jar keeps
// both and sends two csrftoken cookies, which fails the CSRF check.
type nameJar struct {
	cookies []*http.Cookie
}

func (j *nameJar) SetCookies(_ *url.URL, cookies []*http.Cookie) {
	for _, c := range cookies {
		i := slices.IndexFunc(j.cookies, func(k *http.Cookie) bool { return k.Name == c.Name })
		expired := c.MaxAge < 0 || c.Value == "" || (!c.Expires.IsZero() && c.Expires.Before(time.Now()))
		switch {
		case expired && i >= 0:
			j.cookies = slices.Delete(j.cookies, i, i+1)
		case expired:
		case i >= 0:
			j.cookies[i] = &http.Cookie{Name: c.Name, Value: c.Value}
		default:
			j.cookies = append(j.cookies, &http.Cookie{Name: c.Name, Value: c.Value})
		}
	}
}

func (j *nameJar) Cookies(_ *url.URL) []*http.Cookie { return j.cookies }

// parseCookieHeader splits "a=1; b=2" into cookies.
func parseCookieHeader(h string) []*http.Cookie {
	var out []*http.Cookie
	for _, part := range strings.Split(h, ";") {
		name, value, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok || strings.TrimSpace(name) == "" {
			continue
		}
		out = append(out, &http.Cookie{Name: strings.TrimSpace(name), Value: strings.TrimSpace(value)})
	}
	return out
}

func (s *LiveSource) timeout() time.Duration {
	if s.Client != nil && s.Client.Timeout > 0 {
		return s.Client.Timeout
	}
	return 60 * time.Second
}
