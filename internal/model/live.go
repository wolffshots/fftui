package model

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Auth defaults captured from the live web app. Login is a CSRF-protected
// session flow on a *separate* host from the data API:
//
//	GET  {auth}/api/auth/get-csrf-token/   -> {"csrf_token"} + csrftoken cookie
//	POST {auth}/api/auth/login/            -> {"arb_auth_token"} (Max-Age 3600s)
//
// The arb_auth_token is then used as "Token <token>" against the srv data API.
const (
	defaultDataURL  = "https://srv.futureforex.co.za"
	defaultAuthURL  = "https://main.futureforex.co.za"
	defaultAuthOrin = "https://account.futureforex.co.za" // Origin/Referer the API expects
	csrfPath        = "/api/auth/get-csrf-token/"
	loginPath       = "/api/auth/login/" // OTP completes by re-POSTing here with otp_token/otp_method
)

// LiveSource pulls cycles live from the brokerage API. Fetch reads the
// full history from the dashboard's CSV export (cycle_list/<client>/?download=csv);
// the arb.go methods read the live current-cycle status and market spread.
type LiveSource struct {
	Token    string       // raw token or "Token <token>"; if empty, minted via session or login
	Session  string       // website session cookies on the auth host ("sessionid=..."); mints new tokens
	ClientID string       // your client id from the dashboard URL, e.g. "1234"
	BaseURL  string       // data host, e.g. https://srv.futureforex.co.za
	AuthURL  string       // auth host, e.g. https://main.futureforex.co.za
	Client   *http.Client // optional; defaults to a 60s client

	// Credentials for the login flow, used when Token is empty.
	Username string
	Password string

	// OTPFunc is called when the account requires an OTP: it receives the
	// server's message and the offered channels and must return the code the
	// user enters. If nil, an OTP-required login fails with an explanatory error.
	// Only wire this to an interactive prompt before the alt-screen UI starts —
	// it reads from the terminal.
	OTPFunc func(detail string, channels []string) (string, error)

	// otpErr latches "login needs an OTP nobody can enter" (OTPFunc is nil once
	// the UI is running, and the token expires ~hourly). Every login POST makes
	// the server text the user a fresh code, so unattended retries — auto-
	// refresh ticks, r — must fail fast here instead of re-attempting; only a
	// restart re-wires the prompt.
	otpErr error
}

// otpChallenge describes an OTP the login endpoint is waiting for.
type otpChallenge struct {
	detail   string
	channels []string
}

// NewLiveSource builds a source from the environment:
//
//	FF_TOKEN      a token ("<t>" or "Token <t>"); skips login if set
//	FF_SESSION    website session cookies from a browser ("sessionid=..." or
//	              a bare sessionid); mints new tokens without a login
//	FF_USERNAME   \ used to mint a token via the CSRF login flow
//	FF_PASSWORD   /
//	FF_CLIENT_ID  client id in /api/cycle_list/<id>/ (optional; auto-detected)
//	FF_BASE_URL   data host   (default https://srv.futureforex.co.za)
//	FF_AUTH_URL   auth host   (default https://main.futureforex.co.za)
func NewLiveSource() *LiveSource {
	clientID := os.Getenv("FF_CLIENT_ID")
	base := os.Getenv("FF_BASE_URL")
	if base == "" {
		base = defaultDataURL
	}
	auth := os.Getenv("FF_AUTH_URL")
	if auth == "" {
		auth = defaultAuthURL
	}
	return &LiveSource{
		Token:    os.Getenv("FF_TOKEN"),
		Session:  normalizeSession(os.Getenv("FF_SESSION")),
		ClientID: clientID,
		BaseURL:  strings.TrimRight(base, "/"),
		AuthURL:  strings.TrimRight(auth, "/"),
		Client:   &http.Client{Timeout: 60 * time.Second},
		Username: os.Getenv("FF_USERNAME"),
		Password: os.Getenv("FF_PASSWORD"),
	}
}

// EnsureToken makes sure the source has a token the API accepts. It reuses a
// configured or cached token, and checks it with one cheap request. If the
// API rejects it, it mints a new one from the website session, then from a
// login (with any OTP prompt via OTPFunc). Call it before the alt-screen UI
// starts so an OTP prompt lands on the terminal.
func (s *LiveSource) EnsureToken(ctx context.Context) error {
	if err := s.ensureToken(ctx); err != nil {
		return err
	}
	_, err := s.authGet(ctx, "/api/client_list/")
	return err
}

// Logout removes this account's cached token and session so the next run logs
// in afresh (re-prompting for an OTP if the account needs one).
func (s *LiveSource) Logout() {
	clearToken(tokenCacheFile(s.Username))
	clearToken(sessionCacheFile(s.Username))
}

// ErrNeedBrowserLogin marks a source that has no token and no way to mint
// one: no valid session and no credentials. The caller can ask the user for
// a session or token from a browser.
var ErrNeedBrowserLogin = errors.New("no valid token or website session, and no FF_USERNAME/FF_PASSWORD to log in")

// ensureToken loads a token when none is set: the cache first, then a mint.
// A no-op if a token is already present.
func (s *LiveSource) ensureToken(ctx context.Context) error {
	if s.Session == "" {
		if c, ok := loadSession(sessionCacheFile(s.Username)); ok {
			s.Session = c
		}
	}
	if s.Token != "" {
		return nil
	}
	// Reuse a cached token. The API decides if it is still valid: a 401 sends
	// authGet back through mint.
	if tok, ok := loadToken(tokenCacheFile(s.Username)); ok {
		s.Token = tok
		return nil
	}
	return s.mint(ctx)
}

// mint gets a new token. It tries the website session first, because that
// needs no Turnstile check and no OTP. Then it tries a login.
func (s *LiveSource) mint(ctx context.Context) error {
	token, err := s.mintFromSession(ctx)
	if err != nil && !errors.Is(err, ErrNoSession) {
		return err
	}
	if err != nil {
		sessErr := err
		if s.otpErr != nil {
			return s.otpErr // don't re-attempt the login: every POST texts another code
		}
		if s.Username == "" || s.Password == "" {
			return fmt.Errorf("%w (%v)", ErrNeedBrowserLogin, sessErr)
		}
		if token, err = s.loginFlow(ctx); err != nil {
			// Show why the session did not work as well as why the login failed.
			return fmt.Errorf("%w (before the login: %v)", err, sessErr)
		}
	}
	s.Token = token
	saveToken(tokenCacheFile(s.Username), token, time.Now()) // persist for the next run
	return nil
}

// loginFlow runs the CSRF + login flow and keeps the session it opens.
func (s *LiveSource) loginFlow(ctx context.Context) (string, error) {
	// A dedicated client with a cookie jar so the csrftoken cookie set by the
	// GET is replayed on the login POST (Django's double-submit CSRF check).
	jar, err := cookiejar.New(nil)
	if err != nil {
		return "", err
	}
	client := &http.Client{Timeout: s.timeout(), Jar: jar}

	csrf, err := s.fetchCSRF(ctx, client)
	if err != nil {
		return "", err
	}
	token, err := s.login(ctx, client, csrf)
	if err != nil {
		return "", err
	}
	// The login also opens a website session. Keep it to mint later tokens.
	if u, err := url.Parse(s.AuthURL); err == nil {
		s.keepSession(jar.Cookies(u))
	}
	return token, nil
}

// fetchCSRF performs step 1: GET the csrf token (also sets the csrftoken cookie).
func (s *LiveSource) fetchCSRF(ctx context.Context, client *http.Client) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.AuthURL+csrfPath, nil)
	if err != nil {
		return "", err
	}
	s.setBrowserHeaders(req)
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("csrf request: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("csrf %s: %s", resp.Status, strings.TrimSpace(string(raw)))
	}
	var out struct {
		CSRFToken string `json:"csrf_token"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.CSRFToken == "" {
		return "", fmt.Errorf("csrf response missing csrf_token: %s", strings.TrimSpace(string(raw)))
	}
	return out.CSRFToken, nil
}

// login performs step 2: POST credentials and return the arb_auth_token. When
// the account has OTP enabled the first POST comes back as error.otp_required
// (the server sends a code to the user's phone); it then asks OTPFunc for the
// code, verifies it, and completes the login.
func (s *LiveSource) login(ctx context.Context, client *http.Client, csrf string) (string, error) {
	token, otp, err := s.attemptLogin(ctx, client, csrf, "", "")
	if err != nil {
		return "", err
	}
	if otp == nil {
		return token, nil // no OTP needed
	}

	if s.OTPFunc == nil {
		ch := strings.Join(otp.channels, "/")
		s.otpErr = fmt.Errorf("login requires an OTP (%s): %s — restart fftui to enter it on the terminal", ch, otp.detail)
		return "", s.otpErr
	}
	code, err := s.OTPFunc(otp.detail, otp.channels)
	if err != nil {
		return "", fmt.Errorf("OTP entry: %w", err)
	}
	code = strings.TrimSpace(code)
	if code == "" {
		return "", fmt.Errorf("no OTP code entered")
	}

	// The OTP is completed by re-submitting the login with otp_token/otp_method;
	// the pending session cookie from the first attempt ties the two together.
	method := "whatsapp"
	if len(otp.channels) > 0 {
		method = otp.channels[0]
	}
	token, otp, err = s.attemptLogin(ctx, client, csrf, code, method)
	if err != nil {
		return "", err
	}
	if otp != nil {
		return "", fmt.Errorf("OTP not accepted — check the code and try again")
	}
	if token == "" {
		return "", fmt.Errorf("login did not complete after OTP verification")
	}
	return token, nil
}

// attemptLogin POSTs the credentials (optionally with an OTP), returning the
// token on success or a non-nil otpChallenge when the API asks for an OTP.
func (s *LiveSource) attemptLogin(ctx context.Context, client *http.Client, csrf, otpToken, otpMethod string) (string, *otpChallenge, error) {
	// remember_me asks the auth host for a long (30 day) session, which
	// mintFromSession then uses. The website sends it from its phone login.
	payload := map[string]any{"username": s.Username, "password": s.Password, "remember_me": true}
	if otpToken != "" {
		payload["otp_token"] = otpToken
		payload["otp_method"] = otpMethod
	}
	body, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.AuthURL+loginPath, bytes.NewReader(body))
	if err != nil {
		return "", nil, err
	}
	s.setBrowserHeaders(req)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRFToken", csrf)

	resp, err := client.Do(req)
	if err != nil {
		return "", nil, fmt.Errorf("login request: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return parseLoginResponse(resp.StatusCode, raw)
}

// parseLoginResponse interprets a login POST: the arb_auth_token on success, a
// non-nil otpChallenge when the API returns error.otp_required, or an error.
func parseLoginResponse(status int, raw []byte) (string, *otpChallenge, error) {
	var body struct {
		ArbAuthToken string   `json:"arb_auth_token"`
		Detail       string   `json:"detail"`
		Type         string   `json:"type"`
		OTPChannels  []string `json:"otp_channels"`
	}
	_ = json.Unmarshal(raw, &body)

	if body.Type == "error.otp_required" {
		return "", &otpChallenge{detail: body.Detail, channels: body.OTPChannels}, nil
	}
	if body.Type == "turnstile_verification_failed" {
		return "", nil, fmt.Errorf("%w (%d): %s", ErrTurnstile, status, strings.TrimSpace(string(raw)))
	}
	if status < 200 || status >= 300 {
		return "", nil, fmt.Errorf("login failed (%d): %s", status, strings.TrimSpace(string(raw)))
	}
	if body.ArbAuthToken == "" {
		return "", nil, fmt.Errorf("login succeeded but no arb_auth_token in response: %s", strings.TrimSpace(string(raw)))
	}
	return body.ArbAuthToken, nil, nil
}

// setBrowserHeaders adds the Origin/Referer/Accept the API's CSRF/CORS checks
// expect (the endpoints reject requests without a matching Origin).
func (s *LiveSource) setBrowserHeaders(req *http.Request) {
	req.Header.Set("Accept", "application/json, */*")
	req.Header.Set("Origin", defaultAuthOrin)
	req.Header.Set("Referer", defaultAuthOrin+"/login")
}

func (s *LiveSource) httpClient() *http.Client {
	if s.Client != nil {
		return s.Client
	}
	return &http.Client{Timeout: 60 * time.Second}
}

// ErrTurnstile marks a login the auth host rejected because it carried no
// Cloudflare Turnstile token. The website now sends cf_turnstile_response with
// every login. Only a real browser can solve that check, so fftui cannot mint a
// token itself. The caller can ask the user for a token from a browser session.
var ErrTurnstile = errors.New("the website now requires a Cloudflare Turnstile check that fftui cannot pass")

// SetToken stores a token the user supplied (for example one copied from a
// browser session) and caches it so later runs reuse it.
func (s *LiveSource) SetToken(token string) {
	token = strings.TrimSpace(token)
	if token == "" {
		return
	}
	s.Token = token
	s.otpErr = nil
	saveToken(tokenCacheFile(s.Username), token, time.Now())
}

// errUnauthorized marks a 401 from the data API so authGet can re-mint the token.
var errUnauthorized = errors.New("unauthorized")

// Fetch pulls the full cycle history via the dashboard's CSV export
// (cycle_list/<id>/?download=csv). Unlike the JSON list endpoint, the export
// carries real End Date, Trade Type and ZAR out columns, so live cycles get the
// correct hold days — and it is the exact format parseCSV already handles for
// the --csv file. authGet re-mints the token once on a 401 so the app's `r`
// refresh still recovers from the ~hourly token expiry.
func (s *LiveSource) Fetch(ctx context.Context) ([]Cycle, error) {
	id, err := s.resolveClientID(ctx)
	if err != nil {
		return nil, err
	}
	raw, err := s.authGet(ctx, fmt.Sprintf("/api/cycle_list/%s/?download=csv", id))
	if err != nil {
		return nil, err
	}
	return parseCSV(bytes.NewReader(raw))
}

// resolveClientID returns the client id for the account-scoped endpoints. When
// FF_CLIENT_ID is set it is used as-is; otherwise it is discovered from the
// account's client_list/ after login and cached on the source. Accounts with no
// arbitrage client — or more than one — return an error asking for FF_CLIENT_ID.
func (s *LiveSource) resolveClientID(ctx context.Context) (string, error) {
	if s.ClientID != "" {
		return s.ClientID, nil
	}
	raw, err := s.authGet(ctx, "/api/client_list/")
	if err != nil {
		return "", fmt.Errorf("discover client id: %w", err)
	}
	ids, err := parseClientIDs(raw)
	if err != nil {
		return "", err
	}
	switch len(ids) {
	case 0:
		return "", fmt.Errorf("no arbitrage client found on this account; set FF_CLIENT_ID")
	case 1:
		s.ClientID = strconv.FormatInt(ids[0], 10)
		return s.ClientID, nil
	default:
		return "", fmt.Errorf("account has %d clients; set FF_CLIENT_ID to choose one", len(ids))
	}
}

// parseClientIDs extracts the client ids from a client_list/ response, accepting
// either the DRF-paginated object ({results:[…]}) or a bare array.
func parseClientIDs(raw []byte) ([]int64, error) {
	type clientRef struct {
		ID int64 `json:"id"`
	}
	var page struct {
		Results []clientRef `json:"results"`
	}
	var items []clientRef
	if json.Unmarshal(raw, &page) == nil && page.Results != nil {
		items = page.Results
	} else if err := json.Unmarshal(raw, &items); err != nil {
		return nil, fmt.Errorf("decode client_list: %s", strings.TrimSpace(string(raw)))
	}
	ids := make([]int64, len(items))
	for i, it := range items {
		ids[i] = it.ID
	}
	return ids, nil
}

// authHeader normalises the token into a full Authorization header value.
func authHeader(token string) string {
	token = strings.TrimSpace(token)
	if strings.HasPrefix(strings.ToLower(token), "token ") {
		return token
	}
	return "Token " + token
}

// flexFloat unmarshals a JSON number that may be encoded as a string, or
// wrapped in an object under "amount" (the allowance breakdowns do that).
type flexFloat float64

func (f *flexFloat) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '{' {
		var o struct {
			Amount flexFloat `json:"amount"`
		}
		if err := json.Unmarshal(b, &o); err != nil {
			return err
		}
		*f = o.Amount
		return nil
	}
	s := strings.Trim(string(b), `"`)
	if s == "" || s == "null" {
		*f = 0
		return nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return err
	}
	*f = flexFloat(v)
	return nil
}
