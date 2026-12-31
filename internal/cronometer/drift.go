package cronometer

// Unauthenticated drift probes for `gwt check` and the scheduled drift-check
// workflow. Nothing here reads or sends a session: every request goes out
// without cookies, and GWT-RPC probes carry a placeholder nonce and user id 0,
// so Cronometer answers NotLoggedInException for a method that exists and
// IncompatibleRemoteServiceException for one that was removed or whose
// signature changed. REST routes answer 401/403 when they exist and need a
// session, and 404 when they are gone.

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"
)

// ProbeNonce is the placeholder nonce unauthenticated RPC probes send.
const ProbeNonce = "cronometer-cli-drift-probe"

// probeDate is the day argument RPC probes send. Without a session the
// server never reads it.
const probeDate = "2030-03-17"

// writeRPCs are the CronometerService methods the write commands send.
var writeRPCs = []string{
	"addFast", "addRepeatItem", "clearDay", "copyDay", "deleteFast", "deleteRepeatItem",
	"editDiaryEntries", "editFast", "removeServing", "retireFood", "setDayComplete", "setUserPreference", "updateDiary",
	"updateMacroTargetTemplate",
}

// UsedRPCs returns every CronometerService method this CLI sends, mapped to
// "read", "write" or "auth".
func UsedRPCs() map[string]string {
	out := map[string]string{}
	for _, m := range ReadMethods {
		out[m] = "read"
	}
	for m := range ReadTemplates {
		out[m] = "read"
	}
	for _, m := range []string{"authenticate", "generateAuthorizationToken", "logout"} {
		out[m] = "auth"
	}
	for _, m := range writeRPCs {
		out[m] = "write"
	}
	for _, k := range entryKinds {
		for _, m := range []string{k.Add, k.Edit, k.Remove} {
			if m != "" {
				out[m] = "write"
			}
		}
	}
	return out
}

// KnownNotInWebBuild are methods this CLI uses that the web app's own
// CronometerService proxy no longer references while the server still
// answers them (checked with an unauthenticated probe and a live read). Any
// other used method missing from the proxy is reported as drift.
//
// getRecentExercises was listed here on 2026-12-10 (absent from the web
// build, still answered by the server). Cronometer removed it from the
// server by 2026-12-15, so it left the gwt read allow-list and is recorded
// in RemovedRPCs instead; it is no longer probed.
//
// deleteFood left the web build by 2026-12-31 (issue #2) while the server
// still answers it. The web app now retires foods with retireFood, so the
// CLI switched to that in v0.6.7 and deleteFood is recorded in RemovedRPCs
// rather than kept here.
var KnownNotInWebBuild = map[string]string{}

var (
	jsStrDefRe   = regexp.MustCompile(`(?:^|[^A-Za-z0-9_$])([A-Za-z_$][A-Za-z0-9_$]*)='([A-Za-z0-9_]*)'`)
	jsProxyRe    = regexp.MustCompile(`\(this,([A-Za-z_$][A-Za-z0-9_$]*|'[A-Za-z0-9_]+'),('[A-Za-z0-9_]+'|[A-Za-z_$][A-Za-z0-9_$]*)\)`)
	proxyService = "CronometerService_Proxy"
)

// ParseProxyMethods extracts the CronometerService method names the compiled
// web app's RPC proxy sends. GWT compiles each proxy method to
// `new X(this,<service>,<method>)`, where <service> and <method> are either
// string literals or variables bound to one (`a='CronometerService_Proxy'`).
// js is the permutation's cache.js plus every deferred fragment.
func ParseProxyMethods(js string) map[string]bool {
	defs := map[string]string{}
	for _, m := range jsStrDefRe.FindAllStringSubmatch(js, -1) {
		defs[m[1]] = m[2]
	}
	lit := func(s string) (string, bool) {
		if strings.HasPrefix(s, "'") {
			return strings.Trim(s, "'"), true
		}
		v, ok := defs[s]
		return v, ok
	}
	out := map[string]bool{}
	for _, m := range jsProxyRe.FindAllStringSubmatch(js, -1) {
		if svc, ok := lit(m[1]); !ok || svc != proxyService {
			continue
		}
		if name, ok := lit(m[2]); ok && name != "" {
			out[name] = true
		}
	}
	return out
}

// WebBuildCheck compares the methods this CLI uses with the web app's proxy.
type WebBuildCheck struct {
	OK           bool              `json:"ok"`
	Result       string            `json:"result"` // ok, drift, indeterminate
	Fragments    int               `json:"fragments"`
	ProxyMethods int               `json:"proxy_methods"`
	UsedMethods  int               `json:"used_methods"`
	Missing      []string          `json:"missing"`
	KnownAbsent  map[string]string `json:"known_absent"`
	Error        string            `json:"error,omitempty"`
}

// maxFragments bounds the deferred-fragment walk (the build had 14 on
// 2026-12-10).
const maxFragments = 200

// minProxyMethods is the smallest proxy we accept as parsed (192 methods on
// 2026-12-10); fewer means the compiled layout changed, not that Cronometer
// removed most of its API.
const minProxyMethods = 40

// FetchWebBuildJS downloads the permutation's cache.js and its deferred
// fragments (deferredjs/<perm>/1.cache.js, 2.cache.js, ... until a 404).
func (c *Client) FetchWebBuildJS(ctx context.Context, perm string) (string, int, error) {
	var b strings.Builder
	resp, body, err := c.get(ctx, c.BaseURL+"/cronometer/"+perm+".cache.js", nil)
	if err != nil {
		return "", 0, fmt.Errorf("fetch GWT permutation: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return "", 0, fmt.Errorf("fetch GWT permutation: HTTP %d", resp.StatusCode)
	}
	b.Write(body)
	n := 0
	for i := 1; i <= maxFragments; i++ {
		resp, body, err := c.get(ctx, fmt.Sprintf("%s/cronometer/deferredjs/%s/%d.cache.js", c.BaseURL, perm, i), nil)
		if err != nil {
			return "", n, fmt.Errorf("fetch deferred fragment %d: %w", i, err)
		}
		if resp.StatusCode == http.StatusNotFound {
			break
		}
		if resp.StatusCode != http.StatusOK {
			return "", n, fmt.Errorf("fetch deferred fragment %d: HTTP %d", i, resp.StatusCode)
		}
		b.WriteByte('\n')
		b.Write(body)
		n++
	}
	return b.String(), n, nil
}

// CheckWebBuild fetches the live build and reports used methods its proxy
// no longer sends.
func (c *Client) CheckWebBuild(ctx context.Context, perm string) WebBuildCheck {
	used := UsedRPCs()
	out := WebBuildCheck{UsedMethods: len(used), Missing: []string{}, KnownAbsent: map[string]string{}}
	js, n, err := c.FetchWebBuildJS(ctx, perm)
	out.Fragments = n
	if err != nil {
		out.Result, out.Error = "indeterminate", err.Error()
		return out
	}
	return CompareWebBuild(ParseProxyMethods(js), n)
}

// CompareWebBuild is CheckWebBuild's comparison step.
func CompareWebBuild(proxy map[string]bool, fragments int) WebBuildCheck {
	used := UsedRPCs()
	out := WebBuildCheck{Fragments: fragments, ProxyMethods: len(proxy), UsedMethods: len(used), Missing: []string{}, KnownAbsent: map[string]string{}}
	if len(proxy) < minProxyMethods {
		out.Result = "drift"
		out.Error = fmt.Sprintf("found %d CronometerService proxy methods in the web build (expected at least %d); the compiled layout changed, so method names could not be checked", len(proxy), minProxyMethods)
		return out
	}
	for m := range used {
		if proxy[m] {
			continue
		}
		if why, ok := KnownNotInWebBuild[m]; ok {
			out.KnownAbsent[m] = why
			continue
		}
		out.Missing = append(out.Missing, m)
	}
	sort.Strings(out.Missing)
	out.OK = len(out.Missing) == 0
	out.Result = "ok"
	if !out.OK {
		out.Result = "drift"
	}
	return out
}

// RPCProbe is one unauthenticated GWT-RPC call.
type RPCProbe struct {
	Method string `json:"method"`
	OK     bool   `json:"ok"`
	Result string `json:"result"` // present, removed_or_changed, unexpected, indeterminate
	Detail string `json:"detail,omitempty"`
}

// probeMethods returns the read/auth methods probed, sorted. Logout is never
// sent; writes are covered by the web-build check only.
func probeMethods() []string {
	seen := map[string]bool{}
	var out []string
	add := func(m string) {
		if m == "logout" || seen[m] {
			return
		}
		if _, gone := RemovedRPCs[m]; gone {
			return
		}
		seen[m] = true
		out = append(out, m)
	}
	for _, m := range ReadMethods {
		add(m)
	}
	for m := range ReadTemplates {
		add(m)
	}
	sort.Strings(out)
	return out
}

// probeBody renders method's request as this CLI sends it, with the
// placeholder nonce and user id 0.
func probeBody(method string, info GWTInfo) (string, error) {
	resolve := func(name string) string {
		if s, ok := info.Policy[name]; ok {
			return s
		}
		if crc, ok := typeCRCs[name]; ok {
			return name + "/" + crc
		}
		if crc, ok := javaCRCs[name]; ok {
			return name + "/" + crc
		}
		return name
	}
	nc := &Client{}
	if r, err := nc.ReadRPC(method, map[string]string{"date": probeDate, "start": probeDate, "end": probeDate, "id": "1"}); err == nil {
		return r.Encode(info.PolicyHeader, ProbeNonce, resolve)
	}
	tpl, ok := ReadTemplates[method]
	if !ok {
		return "", fmt.Errorf("no request builder for %s", method)
	}
	return renderTemplate(tpl, map[string]string{
		"header": info.PolicyHeader, "nonce": ProbeNonce, "user_id": "0",
		"day": "17", "month": "3", "year": "2030",
	}, info.Policy), nil
}

// ClassifyProbe maps an unauthenticated GWT-RPC answer to a probe result.
func ClassifyProbe(status int, body string) (result, detail string) {
	t := strings.TrimSpace(body)
	switch {
	case status == http.StatusTooManyRequests || status >= 500:
		return "indeterminate", fmt.Sprintf("HTTP %d", status)
	case strings.HasPrefix(t, "//EX") && strings.Contains(t, "IncompatibleRemoteServiceException"):
		return "removed_or_changed", "IncompatibleRemoteServiceException"
	case strings.HasPrefix(t, "//EX") && strings.Contains(t, "NotLoggedInException"):
		return "present", "NotLoggedInException"
	case strings.HasPrefix(t, "//OK"):
		return "present", "answered without a session"
	}
	if len(t) > 160 {
		t = t[:160]
	}
	return "unexpected", fmt.Sprintf("HTTP %d: %s", status, t)
}

// ProbeRPCs sends every read/auth method this CLI uses once, without cookies.
func (c *Client) ProbeRPCs(ctx context.Context, info GWTInfo) []RPCProbe {
	var out []RPCProbe
	for _, m := range probeMethods() {
		p := RPCProbe{Method: m}
		body, err := probeBody(m, info)
		if err != nil {
			p.Result, p.Detail = "unexpected", err.Error()
			out = append(out, p)
			continue
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/cronometer/app", strings.NewReader(body))
		if err != nil {
			p.Result, p.Detail = "indeterminate", err.Error()
			out = append(out, p)
			continue
		}
		req.Header.Set("Content-Type", gwtContentType)
		req.Header.Set("X-GWT-Module-Base", gwtModuleBase)
		req.Header.Set("X-GWT-Permutation", info.Permutation)
		resp, raw, err := c.doNoCookies(req)
		if err != nil {
			p.Result, p.Detail = "indeterminate", err.Error()
		} else {
			p.Result, p.Detail = ClassifyProbe(resp.StatusCode, string(raw))
		}
		p.OK = p.Result == "present"
		out = append(out, p)
	}
	return out
}

// doNoCookies sends req through the rate limiter with a cookie-less client.
func (c *Client) doNoCookies(req *http.Request) (*http.Response, []byte, error) {
	saved := c.HTTP
	c.HTTP = &http.Client{Timeout: saved.Timeout, Transport: saved.Transport}
	defer func() { c.HTTP = saved }()
	return c.do(req)
}

// RouteProbe is one unauthenticated REST/web request.
type RouteProbe struct {
	Name   string `json:"name"`
	Route  string `json:"route"`
	Status int    `json:"status"`
	Expect string `json:"expect"`
	OK     bool   `json:"ok"`
	Result string `json:"result"` // auth_required, gone, public, not_found_as_expected, control_failed, form_changed, indeterminate
}

type routeSpec struct {
	name, route, expect string
}

// routeProbes: routes this CLI calls that answer differently when gone
// (404) and when they need a session (401/403), plus a control route that
// must 404. The mobile API answers "Authentication Failed" for any path,
// so it is not probed.
var routeProbes = []routeSpec{
	{"food_detail", "/api/v3/food/27536487", "401/403"},
	{"food_search", "/api/v3/user/0/food-search/string?query=water", "401/403"},
	{"export", "/export?generate=dailySummary&start=" + probeDate + "&end=" + probeDate, "401/403"},
	{"login_form", "/login/", "200 with anticsrf field"},
	{"control_missing_route", "/api/v3/cronometer-cli-drift-probe-no-such-route", "404"},
}

// ClassifyRoute maps one probe answer to a result.
func ClassifyRoute(name string, status int, body []byte) (string, bool) {
	if status == http.StatusTooManyRequests || status >= 500 || status == 0 {
		return "indeterminate", false
	}
	switch name {
	case "control_missing_route":
		if status == http.StatusNotFound {
			return "not_found_as_expected", true
		}
		return "control_failed", false
	case "login_form":
		if status == http.StatusOK && anticsrfRe.Match(body) {
			return "public", true
		}
		if status == http.StatusNotFound {
			return "gone", false
		}
		return "form_changed", false
	}
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return "auth_required", true
	case http.StatusNotFound:
		return "gone", false
	case http.StatusOK:
		return "public", true
	}
	return "unexpected", false
}

// ProbeRoutes sends each route probe once, without cookies.
func (c *Client) ProbeRoutes(ctx context.Context) []RouteProbe {
	var out []RouteProbe
	for _, s := range routeProbes {
		p := RouteProbe{Name: s.name, Route: "GET " + strings.SplitN(s.route, "?", 2)[0], Expect: s.expect}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+s.route, nil)
		if err == nil {
			var resp *http.Response
			var body []byte
			resp, body, err = c.doNoCookies(req)
			if err == nil {
				p.Status = resp.StatusCode
				p.Result, p.OK = ClassifyRoute(s.name, resp.StatusCode, body)
			}
		}
		if err != nil {
			p.Result = "indeterminate"
		}
		out = append(out, p)
	}
	return out
}

// DriftStatus summarizes the probes: "ok", "drift" (something Cronometer
// removed or changed) or "indeterminate" (network, rate limit or 5xx only).
func DriftStatus(build WebBuildCheck, rpcs []RPCProbe, routes []RouteProbe) string {
	drift, unsure := build.Result == "drift", build.Result == "indeterminate"
	for _, p := range rpcs {
		switch p.Result {
		case "present":
		case "indeterminate":
			unsure = true
		default:
			drift = true
		}
	}
	for _, p := range routes {
		switch {
		case p.OK:
		case p.Result == "indeterminate":
			unsure = true
		default:
			drift = true
		}
	}
	switch {
	case drift:
		return "drift"
	case unsure:
		return "indeterminate"
	}
	return "ok"
}
