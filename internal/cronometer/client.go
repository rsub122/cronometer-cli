package cronometer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/rsub122/cronometer-cli/internal/cliutil"
)

const (
	DefaultBaseURL   = "https://cronometer.com"
	gwtContentType   = "text/x-gwt-rpc; charset=UTF-8"
	gwtModuleBase    = "https://cronometer.com/cronometer/"
	defaultUserAgent = "Mozilla/5.0 (X11; Linux x86_64) cronometer-cli/0.1"
)

// ExportKinds maps CLI names to the `generate` values the export route takes.
var ExportKinds = map[string]string{
	"servings":      "servings",
	"daily-summary": "dailySummary",
	"exercises":     "exercises",
	"biometrics":    "biometrics",
	"notes":         "notes",
}

// ExportKindNames returns the CLI export kinds in a stable order.
func ExportKindNames() []string {
	return []string{"servings", "daily-summary", "exercises", "biometrics", "notes"}
}

// Client talks to cronometer.com with a cookie jar.
type Client struct {
	BaseURL   string
	HTTP      *http.Client
	UserAgent string
	Session   *Session
	jar       *cookiejar.Jar
	// limiter paces outbound requests (Cronometer is a consumer web app, so
	// the CLI never bursts) and backs off on HTTP 429.
	limiter *cliutil.AdaptiveLimiter
	// AfterCookieChange, when set, runs after any response that set a
	// cookie. Cronometer rotates the sesnonce cookie on some calls
	// (authenticate); if the rotated value is not persisted before the CLI
	// exits, the saved session is dead. The CLI uses this to save the
	// session file immediately instead of relying on call-site ordering.
	AfterCookieChange func()
	// ExportLedger, when set, guards Export with the cross-process export
	// allowance (see exportcap.go). AfterExport, when set, gets the budget
	// after each export Cronometer answered.
	ExportLedger *ExportLedger
	AfterExport  func(ExportBudget)
	// OnReadRetry, when set, is told when a read is retried after a
	// transient failure (v0.4.12). Retries counts them.
	OnReadRetry func(method string, err error)
	Retries     int
}

// UnavailableError means Cronometer did not answer normally: a network
// failure or an HTTP 502/503/504 (or another 5xx without a GWT exception).
// It is NOT a session problem; the saved session is left as it was.
type UnavailableError struct {
	Status int   // HTTP status, 0 for a network error
	Err    error // network error, when Status is 0
}

func (e *UnavailableError) Error() string {
	if e.Status != 0 {
		return fmt.Sprintf("Cronometer unavailable (HTTP %d); this is not a session problem", e.Status)
	}
	return fmt.Sprintf("Cronometer unavailable (network error: %v); this is not a session problem", e.Err)
}

func (e *UnavailableError) Unwrap() error { return e.Err }

// readRetryDelay is the pause before the single retry of a read.
var readRetryDelay = 750 * time.Millisecond

// RateLimitedError is an HTTP 429 from Cronometer.
type RateLimitedError struct{ RetryAfter string }

func (e *RateLimitedError) Error() string {
	if e.RetryAfter != "" {
		return "cronometer rate limited the request (retry after " + e.RetryAfter + ")"
	}
	return "cronometer rate limited the request (HTTP 429)"
}

// New builds a client; sess may be nil for unauthenticated calls.
func New(timeout time.Duration, sess *Session) *Client {
	jar, _ := cookiejar.New(nil)
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	c := &Client{
		BaseURL:   DefaultBaseURL,
		HTTP:      &http.Client{Jar: jar, Timeout: timeout},
		UserAgent: defaultUserAgent,
		Session:   sess,
		jar:       jar,
		limiter:   cliutil.NewAdaptiveLimiter(4),
	}
	if sess != nil {
		c.restoreCookies()
	}
	return c
}

func (c *Client) baseURL() *url.URL {
	u, _ := url.Parse(c.BaseURL + "/")
	return u
}

// cookieURLs are the paths the web app sets cookies on.
func (c *Client) cookieURLs() []*url.URL {
	a, _ := url.Parse(c.BaseURL + "/")
	b, _ := url.Parse(c.BaseURL + "/cronometer/app")
	return []*url.URL{a, b}
}

func (c *Client) jarCookies() map[string]string {
	out := map[string]string{}
	for _, u := range c.cookieURLs() {
		for _, ck := range c.jar.Cookies(u) {
			out[ck.Name] = ck.Value
		}
	}
	return out
}

func (c *Client) restoreCookies() {
	var cookies []*http.Cookie
	for k, v := range c.Session.Cookies {
		cookies = append(cookies, &http.Cookie{Name: k, Value: v, Path: "/"})
	}
	c.jar.SetCookies(c.baseURL(), cookies)
}

// SnapshotCookies copies the jar back into the session (cookies rotate).
func (c *Client) SnapshotCookies() bool {
	if c.Session == nil {
		return false
	}
	changed := false
	if c.Session.Cookies == nil {
		c.Session.Cookies = map[string]string{}
	}
	for name, value := range c.jarCookies() {
		if c.Session.Cookies[name] != value {
			c.Session.Cookies[name] = value
			changed = true
		}
	}
	return changed
}

func (c *Client) cookie(name string) string {
	return c.jarCookies()[name]
}

func (c *Client) do(req *http.Request) (*http.Response, []byte, error) {
	if c.limiter != nil {
		if err := c.limiter.Wait(req.Context()); err != nil {
			return nil, nil, err
		}
	}
	req.Header.Set("User-Agent", c.UserAgent)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if c.AfterCookieChange != nil && len(resp.Header.Values("Set-Cookie")) > 0 {
		defer c.AfterCookieChange()
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 256<<20))
	if err == nil && resp.StatusCode == http.StatusTooManyRequests {
		if c.limiter != nil {
			c.limiter.OnRateLimit()
		}
		return resp, body, &RateLimitedError{RetryAfter: resp.Header.Get("Retry-After")}
	}
	if c.limiter != nil && err == nil {
		c.limiter.OnSuccess()
	}
	return resp, body, err
}

func (c *Client) get(ctx context.Context, rawURL string, headers map[string]string) (*http.Response, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	return c.do(req)
}

// ---------------------------------------------------------------- discovery

var (
	permutationRe  = regexp.MustCompile(`='([A-F0-9]{32})'`)
	policyHeaderRe = regexp.MustCompile(`'app','([A-F0-9]{32})'`)
)

// DiscoverGWT finds the current permutation and serialization-policy strong
// name from the public GWT bootstrap files, then loads the public policy file
// so type CRCs can be refreshed. No credentials are involved.
func (c *Client) DiscoverGWT(ctx context.Context) (GWTInfo, error) {
	info := GWTInfo{DiscoveredAt: time.Now().UTC()}
	resp, body, err := c.get(ctx, c.BaseURL+"/cronometer/cronometer.nocache.js", nil)
	if err != nil {
		return info, fmt.Errorf("fetch GWT bootstrap: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return info, fmt.Errorf("fetch GWT bootstrap: HTTP %d", resp.StatusCode)
	}
	m := permutationRe.FindSubmatch(body)
	if m == nil {
		return info, errors.New("GWT bootstrap: permutation hash not found")
	}
	info.Permutation = string(m[1])
	resp, body, err = c.get(ctx, c.BaseURL+"/cronometer/"+info.Permutation+".cache.js", nil)
	if err != nil {
		return info, fmt.Errorf("fetch GWT permutation: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return info, fmt.Errorf("fetch GWT permutation: HTTP %d", resp.StatusCode)
	}
	m = policyHeaderRe.FindSubmatch(body)
	if m == nil {
		return info, errors.New("GWT permutation: serialization policy name for 'app' not found")
	}
	info.PolicyHeader = string(m[1])
	resp, body, err = c.get(ctx, c.BaseURL+"/cronometer/"+info.PolicyHeader+".gwt.rpc", nil)
	if err == nil && resp.StatusCode == http.StatusOK {
		info.Policy = ParsePolicy(string(body))
	}
	return info, nil
}

// PolicyCheck reports, for each RPC this CLI uses, which type signatures are
// missing from (or have a different CRC in) the live policy.
type PolicyCheck struct {
	Method  string   `json:"method"`
	OK      bool     `json:"ok"`
	Missing []string `json:"missing,omitempty"`
	Updated []string `json:"crc_updated,omitempty"`
}

// CheckPolicy compares ReadTemplates against a policy map.
func CheckPolicy(policy map[string]string) []PolicyCheck {
	var out []PolicyCheck
	names := make([]string, 0, len(ReadTemplates))
	for k := range ReadTemplates {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, name := range names {
		pc := PolicyCheck{Method: name, OK: true}
		for _, sig := range TypeSignatures(ReadTemplates[name]) {
			typ := sig[:strings.LastIndex(sig, "/")]
			live, ok := policy[typ]
			switch {
			case !ok:
				pc.OK = false
				pc.Missing = append(pc.Missing, sig)
			case live != sig:
				pc.Updated = append(pc.Updated, sig+" -> "+live)
			}
		}
		out = append(out, pc)
	}
	return out
}

// DecodedTypes are the GWT types this CLI reads or writes by field index.
// If the live policy carries a different CRC for one of them, the field
// layout in layouts_gen.go is probably stale (2026-11-02: Serving went
// 2553599101 -> 2895043750 and lost a trailing int, so every getDayInfo with
// a serving failed "ran out of tokens" while the RPC check still passed).
var DecodedTypes = []string{
	"com.cronometer.shared.entries.models.Serving",
	"com.cronometer.shared.entries.models.DayInfo",
	"com.cronometer.shared.entries.models.Day",
	"com.cronometer.shared.entries.models.Time",
	"com.cronometer.shared.entries.changes.AddEntryChange",
	"com.cronometer.shared.biometrics.Biometric",
	"com.cronometer.shared.exercise.Exercise",
	"com.cronometer.shared.notes.Note",
	"com.cronometer.shared.fasting.Fast",
	"com.cronometer.shared.fasting.FastingStats",
	"com.cronometer.shared.repeatitems.RepeatItem",
	"com.cronometer.shared.targets.models.MacroTargetTemplate",
	"com.cronometer.shared.foods.models.Food",
	"com.cronometer.shared.foods.models.FoodMeasures",
	"com.cronometer.shared.foods.models.Measure",
	"com.cronometer.shared.foods.models.Translation",
	"com.cronometer.shared.foods.models.NutrientMap",
	"com.cronometer.shared.foods.models.Nutrient",
	"com.cronometer.shared.foods.models.SearchHit",
	"com.cronometer.shared.metrics.Metric",
}

// LayoutDrift lists DecodedTypes whose live policy CRC differs from the CRC
// the generated layout table was built from ("type: old -> new").
func LayoutDrift(policy map[string]string) []string {
	var out []string
	for _, typ := range DecodedTypes {
		live, ok := policy[typ]
		want, have := typeCRCs[typ]
		if !ok || !have {
			continue
		}
		if live != typ+"/"+want {
			out = append(out, typ+": "+want+" -> "+live[strings.LastIndex(live, "/")+1:])
		}
	}
	return out
}

// -------------------------------------------------------------------- login

var anticsrfRe = regexp.MustCompile(`name="anticsrf"\s+value="([^"]+)"`)

type loginResponse struct {
	Success  bool   `json:"success"`
	Redirect string `json:"redirect"`
	Error    string `json:"error"`
}

// Login performs the web login and GWT authenticate, returning a new session.
// username/password are used for this one POST and are not retained.
func (c *Client) Login(ctx context.Context, username, password string) (*Session, error) {
	info, err := c.DiscoverGWT(ctx)
	if err != nil {
		return nil, &LoginStepError{Step: "gwt_discover", Err: err}
	}
	resp, body, err := c.get(ctx, c.BaseURL+"/login/", nil)
	if err != nil {
		return nil, &LoginStepError{Step: "login_page", Err: loginNetErr(err)}
	}
	if resp.StatusCode != http.StatusOK {
		return nil, &LoginStepError{Step: "login_page", Status: resp.StatusCode, Err: loginStatusErr(resp.StatusCode)}
	}
	m := anticsrfRe.FindSubmatch(body)
	if m == nil {
		return nil, &LoginStepError{Step: "login_page", Status: resp.StatusCode, Err: errors.New("anti-CSRF token not found")}
	}
	form := url.Values{"anticsrf": {string(m[1])}, "username": {username}, "password": {password}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/login", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, body, err = c.do(req)
	if err != nil {
		return nil, &LoginStepError{Step: "credentials", Err: loginNetErr(err)}
	}
	if resp.StatusCode != http.StatusOK {
		return nil, &LoginStepError{Step: "credentials", Status: resp.StatusCode, Err: loginStatusErr(resp.StatusCode)}
	}
	var lr loginResponse
	if err := json.Unmarshal(body, &lr); err != nil {
		return nil, &LoginStepError{Step: "credentials", Status: resp.StatusCode, Err: errors.New("unexpected (non-JSON) response")}
	}
	if lr.Error != "" {
		return nil, &LoginStepError{Step: "credentials", Status: resp.StatusCode, Err: &LoginError{Message: lr.Error}}
	}
	if !lr.Success && lr.Redirect == "" {
		return nil, &LoginStepError{Step: "credentials", Status: resp.StatusCode, Err: errors.New("neither success nor redirect in response")}
	}
	if c.cookie("sesnonce") == "" {
		return nil, &LoginStepError{Step: "credentials", Status: resp.StatusCode, Err: errors.New("login succeeded but no sesnonce cookie was set")}
	}
	c.Session = &Session{GWT: info, Cookies: map[string]string{}, CreatedAt: time.Now().UTC(), AccountHint: MaskEmail(username)}
	r, err := c.authenticate(ctx)
	if err != nil {
		return nil, &LoginStepError{Step: "authenticate", Err: err}
	}
	c.Session.SetDiaryGroupLayout(ParseDiaryGroupLayout(r), time.Now())
	c.SnapshotCookies()
	c.Session.LastUsedAt = time.Now().UTC()
	c.Session.LastVerified = c.Session.LastUsedAt
	return c.Session, nil
}

// LoginStepError says which step of 'auth login' failed and with what HTTP
// status, so the next sign-in failure can be diagnosed (atticoos
// cronometer-mcp #74). Steps, in order: gwt_discover (find the web build),
// login_page (GET /login/ + anti-CSRF token), credentials (POST /login) and
// authenticate (GWT authenticate). It wraps the underlying error, so
// errors.Is/As still see LoginError, UnavailableError, ErrIncompatible, ...
type LoginStepError struct {
	Step   string
	Status int // 0 when no HTTP response is known for the step
	Err    error
}

func (e *LoginStepError) Error() string {
	where := "login step " + e.Step
	if e.Status > 0 {
		where += fmt.Sprintf(" (HTTP %d)", e.Status)
	}
	return where + ": " + e.Err.Error()
}

func (e *LoginStepError) Unwrap() error { return e.Err }

// loginNetErr marks a transport failure during login as UnavailableError
// (429s and cancelled contexts are passed through unchanged).
func loginNetErr(err error) error {
	var rl *RateLimitedError
	if errors.As(err, &rl) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return &UnavailableError{Err: err}
}

func loginStatusErr(status int) error {
	if status >= 500 {
		return &UnavailableError{Status: status}
	}
	return fmt.Errorf("unexpected HTTP %d", status)
}

// LoginError is a credential rejection reported by Cronometer.
type LoginError struct{ Message string }

func (e *LoginError) Error() string { return "Cronometer rejected the login: " + e.Message }

var authUserRe = regexp.MustCompile(`OK\[(\d+),`)

func (c *Client) authenticate(ctx context.Context) (*Response, error) {
	raw, err := c.gwtPost(ctx, tplAuthenticate, nil)
	if err != nil {
		return nil, fmt.Errorf("GWT authenticate: %w", err)
	}
	m := authUserRe.FindStringSubmatch(raw)
	if m == nil {
		return nil, errors.New("GWT authenticate: user id not found in response")
	}
	c.Session.UserID = m[1]
	return DecodeResponse(raw)
}

// --------------------------------------------------------------------- GWT

func (c *Client) vars(extra map[string]string) map[string]string {
	v := map[string]string{"header": c.Session.GWT.PolicyHeader, "nonce": c.cookie("sesnonce"), "user_id": c.Session.UserID}
	for k, val := range extra {
		v[k] = val
	}
	return v
}

func (c *Client) gwtPost(ctx context.Context, tpl string, extra map[string]string) (string, error) {
	raw, err := c.gwtPostBodyRead(ctx, isReadTemplate(tpl), func() (string, error) {
		return renderTemplate(tpl, c.vars(extra), c.Session.GWT.Policy), nil
	})
	if err != nil {
		if m := templateMethodRe.FindStringSubmatch(tpl); m != nil {
			err = withMethod(err, m[1])
		}
	}
	return raw, err
}

var templateMethodRe = regexp.MustCompile(`CronometerService\|([A-Za-z0-9_]+)\|`)

// javaCRCs are GWT's fixed signatures for JRE types (stable across deploys).
var javaCRCs = map[string]string{
	"java.lang.String":                    "2004016611",
	"java.lang.Integer":                   "3438268394",
	"java.lang.Double":                    "858496421",
	"java.lang.Boolean":                   "476441737",
	"java.lang.Long":                      "4227064769",
	"java.util.ArrayList":                 "4159755760",
	"java.util.HashMap":                   "1797211028",
	"java.util.Collections$SingletonList": "1586180994",
	"java.lang.Short":                     "551743396",
}

// ResolveType maps a type name to its "name/crc" signature using the live
// policy, then the generated table, then the JRE table.
func (c *Client) ResolveType(name string) string {
	if c.Session != nil {
		if s, ok := c.Session.GWT.Policy[name]; ok {
			return s
		}
	}
	if crc, ok := typeCRCs[name]; ok {
		return name + "/" + crc
	}
	if crc, ok := javaCRCs[name]; ok {
		return name + "/" + crc
	}
	return name
}

// RenderRPC renders a request with the current session's header and nonce.
// With redact, the nonce is replaced by "<nonce>" (for --dry-run output).
func (c *Client) RenderRPC(r *RPC, redact bool) (string, error) {
	header, nonce := "", ""
	if c.Session != nil {
		header = c.Session.GWT.PolicyHeader
		nonce = c.cookie("sesnonce")
	}
	if redact {
		nonce = "<nonce>"
	}
	if header == "" {
		header = "<policy-strong-name>"
	}
	return r.Encode(header, nonce, c.ResolveType)
}

// CallRPC sends a built request and decodes the response's string table and
// tokens.
func (c *Client) CallRPC(ctx context.Context, r *RPC) (*Response, error) {
	if ReadOnlyMode() && !IsReadMethod(r.Method) {
		return nil, fmt.Errorf("%w: refusing %s (%s is set)", ErrReadOnly, r.Method, ReadOnlyEnv)
	}
	raw, err := c.gwtPostBodyRead(ctx, IsReadMethod(r.Method), func() (string, error) { return c.RenderRPC(r, false) })
	if err != nil {
		return nil, withMethod(err, r.Method)
	}
	return DecodeResponse(raw)
}

// CallValue sends a built request and decodes the returned value with the
// generated layouts.
func (c *Client) CallValue(ctx context.Context, r *RPC) (any, *Response, error) {
	resp, err := c.CallRPC(ctx, r)
	if err != nil {
		return nil, nil, err
	}
	v, err := DecodeValue(resp)
	return v, resp, err
}

// isReadTemplate reports whether a GWT template is safe to send twice:
// authenticate, export-token minting (generateAuthorizationToken changes no
// user data) and the get* read templates. Logout and writes never are.
func isReadTemplate(tpl string) bool {
	if tpl == tplLogout {
		return false
	}
	if tpl == tplAuthenticate {
		return true
	}
	for _, t := range ReadTemplates {
		if t == tpl {
			return true
		}
	}
	return false
}

// transient reports whether err is worth one retry of a read.
func transient(ctx context.Context, err error) bool {
	if err == nil || ctx.Err() != nil {
		return false
	}
	var ue *UnavailableError
	return errors.As(err, &ue)
}

func (c *Client) gwtPostBody(ctx context.Context, build func() (string, error)) (string, error) {
	return c.gwtPostBodyRead(ctx, false, build)
}

// gwtPostBodyRead sends one GWT-RPC call. When read is true, a transient
// failure (network error or HTTP 502/503/504/5xx without a GWT exception)
// is retried once after a short pause, as long as the command's deadline
// has not passed. Writes are never retried: a write that timed out may
// have been applied.
func (c *Client) gwtPostBodyRead(ctx context.Context, read bool, build func() (string, error)) (string, error) {
	if c.Session == nil {
		return "", ErrNoSession
	}
	attempt := func() (string, error) {
		body, err := build()
		if err != nil {
			return "", err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/cronometer/app", strings.NewReader(body))
		if err != nil {
			return "", err
		}
		req.Header.Set("Content-Type", gwtContentType)
		req.Header.Set("X-GWT-Module-Base", gwtModuleBase)
		req.Header.Set("X-GWT-Permutation", c.Session.GWT.Permutation)
		resp, out, err := c.do(req)
		if err != nil {
			var rl *RateLimitedError
			if errors.As(err, &rl) || ctx.Err() != nil {
				return "", err
			}
			return "", &UnavailableError{Err: err}
		}
		text := string(out)
		if resp.StatusCode != http.StatusOK {
			if strings.HasPrefix(strings.TrimSpace(text), "//EX") {
				return "", classifyException(text)
			}
			if resp.StatusCode >= 500 {
				return "", &UnavailableError{Status: resp.StatusCode}
			}
			snippet := strings.TrimSpace(text)
			if len(snippet) > 300 {
				snippet = snippet[:300]
			}
			if snippet != "" {
				return "", fmt.Errorf("GWT-RPC HTTP %d: %s", resp.StatusCode, snippet)
			}
			return "", fmt.Errorf("GWT-RPC HTTP %d", resp.StatusCode)
		}
		if strings.HasPrefix(strings.TrimSpace(text), "//EX") {
			return "", classifyException(text)
		}
		return text, nil
	}
	raw, err := attempt()
	if read && transient(ctx, err) {
		c.Retries++
		if c.OnReadRetry != nil {
			c.OnReadRetry("read", err)
		}
		t := time.NewTimer(readRetryDelay)
		select {
		case <-ctx.Done():
			t.Stop()
		case <-t.C:
			raw, err = attempt()
		}
	}
	if errors.Is(err, ErrIncompatible) {
		// Cronometer redeployed: refresh permutation/policy once and retry.
		info, derr := c.DiscoverGWT(ctx)
		if derr == nil && (info.Permutation != c.Session.GWT.Permutation || info.PolicyHeader != c.Session.GWT.PolicyHeader) {
			c.Session.GWT = info
			raw, err = attempt()
		}
		if derr == nil && errors.Is(err, ErrIncompatible) {
			// Pinned to the live build and still rejected: this method was
			// removed or its signature changed (callers name the method).
			err = &RPCChangedError{}
		}
	}
	if err == nil {
		c.Session.LastUsedAt = time.Now().UTC()
	}
	return raw, err
}

// Call sends a read RPC by method name and decodes the response.
func (c *Client) Call(ctx context.Context, method string, extra map[string]string) (*Response, error) {
	tpl, ok := ReadTemplates[method]
	if !ok {
		return nil, fmt.Errorf("unknown RPC %q", method)
	}
	raw, err := c.gwtPost(ctx, tpl, extra)
	if err != nil {
		return nil, err
	}
	return DecodeResponse(raw)
}

var quotedRe = regexp.MustCompile(`"([^"]+)"`)

// exportToken mints a short-lived (3600s) export nonce. Never printed.
func (c *Client) exportToken(ctx context.Context) (string, error) {
	raw, err := c.gwtPost(ctx, tplGenerateAuthToken, nil)
	if err != nil {
		return "", err
	}
	m := quotedRe.FindStringSubmatch(raw)
	if m == nil {
		return "", errors.New("generateAuthorizationToken: token not found in response")
	}
	return m[1], nil
}

// Verify proves the session is live by minting (and discarding) an export token.
func (c *Client) Verify(ctx context.Context) error {
	_, err := c.exportToken(ctx)
	if err == nil {
		c.Session.LastVerified = time.Now().UTC()
	}
	return err
}

// Logout ends the server-side session (best effort).
func (c *Client) Logout(ctx context.Context) error {
	_, err := c.gwtPost(ctx, tplLogout, nil)
	return err
}

// Settings re-runs authenticate and returns the requested String->String
// entries of the user settings map.
func (c *Client) Settings(ctx context.Context, keys ...string) (map[string]string, error) {
	r, err := c.authenticate(ctx)
	if err != nil {
		return nil, err
	}
	return ParseSettings(r, keys...), nil
}

// DefaultDiaryGroups is what Cronometer uses when the settings map carries
// no DGnn keys (no custom group names): Uncategorized at wire index 0 and
// the four standard meals at 1-4. Verified live on such an account
// (2026-11-23): notes written to groups 0-4 export as Uncategorized,
// Breakfast, Lunch, Dinner, Snacks. Accounts that DO carry DGnn keys can use
// a different layout (DG01 = Breakfast, i.e. Breakfast at 0), so this must
// only be used when the settings were read and had no DGnn keys.
func DefaultDiaryGroups() []DiaryGroup {
	out := []DiaryGroup{}
	for i, n := range []string{"Uncategorized", "Breakfast", "Lunch", "Dinner", "Snacks"} {
		out = append(out, DiaryGroup{WireIndex: i, SettingsKey: fmt.Sprintf("DG%02d", i+1), Name: n, Enabled: true, Source: "default"})
	}
	return out
}

// DiaryGroupsLive re-runs authenticate to read the settings map.
func (c *Client) DiaryGroupsLive(ctx context.Context) ([]DiaryGroup, error) {
	g, _, err := c.DiaryGroupsLiveRaw(ctx)
	return g, err
}

// DiaryGroupsLiveRaw is DiaryGroupsLive that also returns the decoded
// authenticate response (for --raw debugging).
func (c *Client) DiaryGroupsLiveRaw(ctx context.Context) ([]DiaryGroup, *Response, error) {
	r, err := c.authenticate(ctx)
	if err != nil {
		return nil, nil, err
	}
	l := ParseDiaryGroupLayout(r)
	c.Session.SetDiaryGroupLayout(l, time.Now())
	return l.Groups, r, nil
}

// ------------------------------------------------------------------ export

// Export downloads one CSV export kind for [start, end] (YYYY-MM-DD).
func (c *Client) Export(ctx context.Context, kind, start, end string) (string, error) {
	gen, ok := ExportKinds[kind]
	if !ok {
		return "", fmt.Errorf("unknown export kind %q", kind)
	}
	release := func() {}
	if c.ExportLedger != nil {
		rel, _, err := c.ExportLedger.Reserve(kind)
		if err != nil {
			var capErr *ExportCapError
			if errors.As(err, &capErr) {
				return "", err
			}
			// An unreadable/unwritable ledger must not block reads; the
			// export goes ahead uncounted.
			rel = func() {}
		}
		release = rel
	}
	text, err := c.export(ctx, kind, gen, start, end)
	var rl *RateLimitedError
	switch {
	case errors.As(err, &rl):
		release()
		if c.ExportLedger != nil {
			reason := "HTTP 429"
			if rl.RetryAfter != "" {
				reason += ", Retry-After " + rl.RetryAfter
			}
			_, _ = c.ExportLedger.RecordRateLimited(reason)
		}
		return "", err
	case err != nil:
		var answered *exportHTTPError
		if !errors.As(err, &answered) {
			release() // never produced an export: give the slot back
		}
		return "", err
	}
	if c.ExportLedger != nil && c.AfterExport != nil {
		c.AfterExport(c.ExportLedger.Status())
	}
	return text, nil
}

// exportHTTPError is a non-200 answer from /export; the slot stays counted
// (Cronometer may have counted it).
type exportHTTPError struct {
	kind   string
	status int
}

func (e *exportHTTPError) Error() string { return fmt.Sprintf("export %s: HTTP %d", e.kind, e.status) }

func (c *Client) export(ctx context.Context, kind, gen, start, end string) (string, error) {
	token, err := c.exportToken(ctx)
	if err != nil {
		return "", err
	}
	q := url.Values{"nonce": {token}, "generate": {gen}, "start": {start}, "end": {end}}
	resp, body, err := c.get(ctx, c.BaseURL+"/export?"+q.Encode(), map[string]string{
		"Sec-Fetch-Dest": "document",
		"Sec-Fetch-Mode": "navigate",
		"Sec-Fetch-Site": "same-origin",
	})
	if err != nil {
		var rl *RateLimitedError
		if errors.As(err, &rl) {
			return "", err
		}
		return "", fmt.Errorf("export %s: %w", kind, err)
	}
	text := string(body)
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return "", ErrNotLoggedIn
	}
	if resp.StatusCode != http.StatusOK {
		return "", &exportHTTPError{kind: kind, status: resp.StatusCode}
	}
	if looksLikeHTML(text) {
		return "", ErrNotLoggedIn
	}
	return text, nil
}

func looksLikeHTML(s string) bool {
	t := strings.ToLower(strings.TrimSpace(s))
	return strings.HasPrefix(t, "<!doctype html") || strings.HasPrefix(t, "<html")
}

// -------------------------------------------------------------- food search

// FoodHit is one food-search result. FoodSourceID and FoodID are the same
// value: the id getFood, diary add --food and foods measures take.
// DefaultMeasureID is the payload's "measureId" (the hit's default serving
// measure); before v0.4.4 it was mislabeled food_id, which getFood rejects.
type FoodHit struct {
	FoodSourceID     int64  `json:"food_source_id"`
	FoodID           int64  `json:"food_id"`
	DefaultMeasureID int64  `json:"default_measure_id"`
	Name             string `json:"name"`
	MeasureDesc      string `json:"measure_desc"`
	Score            any    `json:"score"`
	Source           string `json:"source"`
	Type             string `json:"type"`
}

// SearchFoods calls the REST food search the web app uses
// (/api/v3/user/{id}/food-search/string). The payload's "id" is the food id
// getFood accepts; "measureId" is a measure of that food (verified live
// 2026-10-26: Water id 27536487, measureId 75114657 = its "fl oz" measure).
func (c *Client) SearchFoods(ctx context.Context, query string, max int, sources, tab, typ string) ([]FoodHit, error) {
	if c.Session == nil {
		return nil, ErrNoSession
	}
	q := url.Values{
		"query":       {strings.ToUpper(query)},
		"maxResults":  {strconv.Itoa(max)},
		"sources":     {sources},
		"categoryId":  {"0"},
		"selectedTab": {tab},
		"type":        {typ},
	}
	u := fmt.Sprintf("%s/api/v3/user/%s/food-search/string?%s", c.BaseURL, url.PathEscape(c.Session.UserID), q.Encode())
	resp, body, err := c.get(ctx, u, map[string]string{"Accept": "application/json"})
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, ErrNotLoggedIn
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("food search: HTTP %d", resp.StatusCode)
	}
	var raw []map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("food search: unexpected response: %w", err)
	}
	out := make([]FoodHit, 0, len(raw))
	for _, h := range raw {
		out = append(out, FoodHit{
			FoodSourceID:     toInt(h["id"]),
			FoodID:           toInt(h["id"]),
			DefaultMeasureID: toInt(h["measureId"]),
			Name:             toStr(h["name"]),
			MeasureDesc:      toStr(h["measureDisplayName"]),
			Score:            h["score"],
			Source:           toStr(h["source"]),
			Type:             toStr(h["type"]),
		})
	}
	c.Session.LastUsedAt = time.Now().UTC()
	return out, nil
}

func toInt(v any) int64 {
	switch x := v.(type) {
	case float64:
		return int64(x)
	case string:
		n, _ := strconv.ParseInt(x, 10, 64)
		return n
	}
	return 0
}

func toStr(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

func sortStrings(s []string) { sort.Strings(s) }

// ReadOnlyEnv, when set to 1/true/yes, makes CallRPC refuse every RPC that is
// not a read (get*/find*). cronometer-mcp --read-only sets it in its own
// environment, so the companion CLI processes it spawns refuse writes too,
// even if a write tool were somehow reached. Templated reads (authenticate,
// generateAuthorizationToken, the ReadTemplates calls) do not go through
// CallRPC and are unaffected.
const ReadOnlyEnv = "CRONOMETER_READ_ONLY"

// ErrReadOnly is returned for a write RPC while ReadOnlyEnv is set.
var ErrReadOnly = errors.New("read-only mode")

// ReadOnlyMode reports whether ReadOnlyEnv is set to a true value.
func ReadOnlyMode() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(ReadOnlyEnv))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// IsReadMethod reports whether a CronometerService method only reads.
// Every read the CLI sends is get* or find*; every write is add*, edit*,
// remove*, delete*, update*, copy*, clear*, set*.
func IsReadMethod(method string) bool {
	return strings.HasPrefix(method, "get") || strings.HasPrefix(method, "find")
}
