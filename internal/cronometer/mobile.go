package cronometer

// Cronometer mobile API (mobile.cronometer.com) sign-in.
//
// The request shapes (login payload, auth block, headers, the null timezone
// rule, and the second-factor detection) follow atticoos/cronometer-mcp
// (MIT License, Copyright (c) 2026 Atticus White),
// https://github.com/atticoos/cronometer-mcp, specs/cronometer-mobile.yaml and
// packages/cronometer-client/src/mobile.ts. See NOTICE.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	DefaultMobileBaseURL = "https://mobile.cronometer.com"
	mobileLoginBuild     = "4.48.2 b2807-a"
	mobileLoginDevice    = "Android 14 (SDK 34), Google Pixel 6 Pro"
	mobileUserAgent      = "Dart/3.9 (dart:io)"
	mobileAPIVersion     = 3
	mobileOS             = "Android"
	mobileBuild          = "2807"
	mobileFlavour        = "free"
	// PendingMobileTTL is how long a saved challenge is offered for --code.
	// Cronometer does not say how long its codes live; this is only a local
	// guard so a stale pending file is not reused days later.
	PendingMobileTTL = 30 * time.Minute
)

// MobileSession is the persisted mobile sign-in. SessionKey is a secret.
type MobileSession struct {
	Version     int       `json:"version"`
	UserID      int64     `json:"user_id"`
	SessionKey  string    `json:"session_key"`
	AccountHint string    `json:"account_hint,omitempty"`
	Timezone    string    `json:"timezone,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	LastUsedAt  time.Time `json:"last_used_at"`
}

// MobileChallenge is what step one saves when Cronometer asks for a code.
// It never holds the password, the email, or any token.
type MobileChallenge struct {
	Version       int       `json:"version"`
	AccountHint   string    `json:"account_hint"`
	SecondFactor  bool      `json:"second_factor"`
	ServerMessage string    `json:"server_message,omitempty"` // sanitized
	ServerFields  []string  `json:"server_fields,omitempty"`  // response key names only
	RequestedAt   time.Time `json:"requested_at"`
	ExpiresAt     time.Time `json:"expires_at"`
}

// ErrSecondFactor means Cronometer wants a one-time code; the challenge
// describes it.
var ErrSecondFactor = errors.New("cronometer requires a one-time code")

// MobileLoginError is a sanitized login failure.
type MobileLoginError struct {
	Kind    string // credentials | session | upstream
	Message string // sanitized
	// Step is the request that failed: "mobile_login" for /api/v2/login,
	// otherwise the endpoint path (for example /api/v2/get_myfoods).
	Step string
	// Status is the HTTP status of the failing response (0 when no
	// response arrived).
	Status int
}

func (e *MobileLoginError) where() string {
	switch {
	case e.Step != "" && e.Status > 0:
		return fmt.Sprintf(" [step %s, HTTP %d]", e.Step, e.Status)
	case e.Step != "":
		return " [step " + e.Step + "]"
	case e.Status > 0:
		return fmt.Sprintf(" [HTTP %d]", e.Status)
	}
	return ""
}

func (e *MobileLoginError) Error() string {
	if e.Kind == "session" {
		msg := "cronometer mobile session is no longer valid"
		if e.Message != "" {
			msg += ": " + e.Message
		}
		return msg + e.where() + "; log in again with: cronometer-pp-cli auth mobile-login"
	}
	if e.Message == "" {
		return "cronometer mobile login failed: " + e.Kind + e.where()
	}
	return "cronometer mobile login failed: " + e.Kind + ": " + e.Message + e.where()
}

// MobileClient talks to mobile.cronometer.com.
type MobileClient struct {
	BaseURL string
	HTTP    *http.Client
}

func NewMobile(timeout time.Duration) *MobileClient {
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	return &MobileClient{BaseURL: DefaultMobileBaseURL, HTTP: &http.Client{Timeout: timeout}}
}

type mobileAuth struct {
	UserID  *int64  `json:"userId"`
	Token   *string `json:"token"`
	API     int     `json:"api"`
	OS      string  `json:"os"`
	Build   string  `json:"build"`
	Flavour string  `json:"flavour"`
}

func newMobileAuth(userID *int64, token *string) mobileAuth {
	return mobileAuth{UserID: userID, Token: token, API: mobileAPIVersion, OS: mobileOS, Build: mobileBuild, Flavour: mobileFlavour}
}

func (m *MobileClient) post(ctx context.Context, endpoint string, body any) (map[string]any, int, error) {
	buf, err := json.Marshal(body)
	if err != nil {
		return nil, 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(m.BaseURL, "/")+endpoint, bytes.NewReader(buf))
	if err != nil {
		return nil, 0, err
	}
	// text/plain matches the Android app's wire format even though the body is JSON.
	req.Header.Set("Content-Type", "text/plain; charset=utf-8")
	req.Header.Set("User-Agent", mobileUserAgent)
	resp, err := m.HTTP.Do(req)
	if err != nil {
		return nil, 0, &MobileLoginError{Kind: "upstream", Message: "request failed: " + scrubURLError(err), Step: stepName(endpoint)}
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, resp.StatusCode, &MobileLoginError{Kind: "upstream", Message: "read response failed", Step: stepName(endpoint), Status: resp.StatusCode}
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, resp.StatusCode, &MobileLoginError{Kind: "upstream", Message: "non-JSON response body", Step: stepName(endpoint), Status: resp.StatusCode}
	}
	return out, resp.StatusCode, nil
}

// stepName labels a mobile request for error messages (atticoos
// cronometer-mcp #74): the login call is "mobile_login", anything else is
// its endpoint path.
func stepName(endpoint string) string {
	if endpoint == "/api/v2/login" {
		return "mobile_login"
	}
	return endpoint
}

func scrubURLError(err error) string {
	var ue interface{ Unwrap() error }
	if errors.As(err, &ue) && ue.Unwrap() != nil {
		return ue.Unwrap().Error()
	}
	return err.Error()
}

// secondFactorRe is atticoos/cronometer-mcp's mentionsSecondFactor pattern.
var secondFactorRe = regexp.MustCompile(`(?i)two[- ]?factor|one[- ]?time|verification|authenticator|usercode|otp|2fa`)

// secondFactorMsgRe also accepts a plain "code" in the human-readable message.
var secondFactorMsgRe = regexp.MustCompile(`(?i)two[- ]?factor|one[- ]?time|verification|authenticator|usercode|user_code|otp|2fa|\bcode\b`)

// MobileLogin sends /api/v2/login. code=="" is step one. On a second-factor
// prompt it returns (nil, challenge, ErrSecondFactor). The password and
// email are only placed in the request body.
func (m *MobileClient) MobileLogin(ctx context.Context, email, password, code string) (*MobileSession, *MobileChallenge, error) {
	var userCode *string
	if c := strings.TrimSpace(code); c != "" {
		userCode = &c
	}
	payload := map[string]any{
		"email":    email,
		"password": password,
		// timezone must stay null: a value is treated as a write to the
		// account's server-side zone.
		"timezone":      nil,
		"userCode":      userCode,
		"build":         mobileLoginBuild,
		"device":        mobileLoginDevice,
		"firebaseToken": "",
		"features": map[string]string{
			"food_search_config": `{"newSearch": true, "newSpellcheck": true}`,
			"use_gpt_autofill":   "true",
		},
		"auth":     newMobileAuth(nil, nil),
		"lastSeen": 0,
		"config":   map[string]int{"call_version": 2},
	}
	data, status, err := m.post(ctx, "/api/v2/login", payload)
	payload = nil
	if err != nil {
		return nil, nil, err
	}
	hint := MaskEmail(email)
	key, _ := data["sessionKey"].(string)
	if (data["result"] == "SUCCESS" || key != "") && key != "" {
		id, ok := asInt64(data["id"])
		if !ok {
			return nil, nil, &MobileLoginError{Kind: "upstream", Message: "login succeeded but no user id was returned", Step: "mobile_login", Status: status}
		}
		tz, _ := data["timezone"].(string)
		now := time.Now().UTC()
		return &MobileSession{Version: 1, UserID: id, SessionKey: key, AccountHint: hint, Timezone: tz, CreatedAt: now, LastUsedAt: now}, nil, nil
	}
	msg := sanitizeServerMessage(data, email)
	if status >= 400 && msg == "" {
		msg = fmt.Sprintf("HTTP %d", status)
	}
	full, _ := json.Marshal(redactSecrets(data))
	if secondFactorMsgRe.MatchString(msg) || (userCode == nil && secondFactorRe.MatchString(string(full))) {
		now := time.Now().UTC()
		ch := &MobileChallenge{Version: 1, AccountHint: hint, SecondFactor: true, ServerMessage: msg, ServerFields: keysOf(data), RequestedAt: now, ExpiresAt: now.Add(PendingMobileTTL)}
		if userCode != nil {
			return nil, ch, &MobileLoginError{Kind: "credentials", Message: "code rejected: " + msg, Step: "mobile_login", Status: status}
		}
		return nil, ch, ErrSecondFactor
	}
	return nil, nil, &MobileLoginError{Kind: "credentials", Message: msg, Step: "mobile_login", Status: status}
}

// GetMyFoods is a read-only call used to verify a mobile session.
func (m *MobileClient) GetMyFoods(ctx context.Context, s *MobileSession) (map[string]any, error) {
	id, tok := s.UserID, s.SessionKey
	body := map[string]any{"auth": newMobileAuth(&id, &tok), "lastSeen": 0, "config": map[string]int{"call_version": 2}}
	data, status, err := m.post(ctx, "/api/v2/get_myfoods", body)
	if err != nil {
		return nil, err
	}
	if status == 401 || status == 403 {
		return nil, &MobileLoginError{Kind: "session", Message: "rejected", Step: "/api/v2/get_myfoods", Status: status}
	}
	if r, _ := data["result"].(string); r == "FAIL" || r == "FAILURE" {
		return nil, classifyMobileFail("/api/v2/get_myfoods", status, data)
	}
	return data, nil
}

// sessionFailRe recognizes a FAIL reason that means the mobile session is
// gone (as opposed to Cronometer rejecting this particular request).
// "Authentication Failed" is what get_myfoods returned on 2026-11-26 for a
// session key that had died after ~71 h idle.
var sessionFailRe = regexp.MustCompile(`(?i)\bsession\b|expired|not logged in|logged out|log ?in again|re-?log ?in|unauthori[sz]ed|unauthenticated|not authenticated|auth(entication)?[ _-]?fail(ed|ure)?|invalid (auth|token|user|key)|bad token|token`)

// verifyEndpoints are mobile calls that carry no user-supplied arguments
// (only the auth block), so a result=FAIL cannot mean "change the request":
// any FAIL from them is treated as a dead session.
var verifyEndpoints = map[string]bool{"/api/v2/get_myfoods": true}

// classifyMobileFail turns a result=FAIL body into an error that keeps
// Cronometer's reason. A reason that reads like a dead session, or any FAIL
// from a verifyEndpoints call, becomes a MobileLoginError{Kind:"session"}
// (exit 4, "log in again"); anything else
// is a MobileAPIError marked Rejected, so callers (and models driving the
// MCP server) see the reason instead of a generic failure and do not retry
// the same request unchanged.
func classifyMobileFail(endpoint string, status int, data map[string]any) error {
	rest := make(map[string]any, len(data))
	for k, v := range data {
		if k != "result" {
			rest[k] = v
		}
	}
	reason := sanitizeServerMessage(rest, "")
	if reason == "" {
		reason = "result=FAIL with no reason given"
	}
	if sessionFailRe.MatchString(reason) || verifyEndpoints[endpoint] {
		return &MobileLoginError{Kind: "session", Message: reason, Step: endpoint, Status: status}
	}
	return &MobileAPIError{Endpoint: endpoint, Status: status, Message: reason, Rejected: true}
}

func asInt64(v any) (int64, bool) {
	switch n := v.(type) {
	case float64:
		return int64(n), true
	case json.Number:
		i, err := n.Int64()
		return i, err == nil
	}
	return 0, false
}

func keysOf(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

var secretKeyRe = regexp.MustCompile(`(?i)token|session|key|password|secret|cookie|auth`)

func redactSecrets(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		if secretKeyRe.MatchString(k) {
			out[k] = "[redacted]"
			continue
		}
		out[k] = v
	}
	return out
}

var emailRe = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)

// sanitizeServerMessage pulls short human-readable strings (result, error,
// message, ...) from a failure body, masks any full email address, and
// drops anything under a secret-looking key.
func sanitizeServerMessage(data map[string]any, email string) string {
	var parts []string
	for _, k := range keysOf(data) {
		if secretKeyRe.MatchString(k) {
			continue
		}
		s, ok := data[k].(string)
		if !ok || s == "" || len(s) > 300 {
			continue
		}
		if email != "" {
			s = strings.ReplaceAll(s, email, MaskEmail(email))
		}
		s = emailRe.ReplaceAllStringFunc(s, func(e string) string {
			if strings.Contains(e, "***") {
				return e
			}
			return MaskEmail(e)
		})
		parts = append(parts, k+"="+s)
	}
	return strings.Join(parts, "; ")
}

// Paths and persistence ------------------------------------------------------

func MobileSessionPath(configDir string) string {
	return filepath.Join(configDir, "mobile-session.json")
}

func MobilePendingPath(configDir string) string {
	return filepath.Join(configDir, "mobile-login-pending.json")
}

func writeJSON0600(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".mobile-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

func readJSON0600(path string, v any) error {
	st, err := os.Stat(path)
	if err != nil {
		return err
	}
	if st.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("refusing to use %s: permissions %v are too open (want 0600)", path, st.Mode().Perm())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

func SaveMobileSession(path string, s *MobileSession) error { return writeJSON0600(path, s) }

func LoadMobileSession(path string) (*MobileSession, error) {
	var s MobileSession
	if err := readJSON0600(path, &s); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNoSession
		}
		return nil, err
	}
	if s.UserID == 0 || s.SessionKey == "" {
		return nil, ErrNoSession
	}
	return &s, nil
}

func SaveMobileChallenge(path string, c *MobileChallenge) error { return writeJSON0600(path, c) }

func LoadMobileChallenge(path string) (*MobileChallenge, error) {
	var c MobileChallenge
	if err := readJSON0600(path, &c); err != nil {
		return nil, err
	}
	return &c, nil
}
