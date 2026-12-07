// Package cronometer implements the Cronometer web-app transport: the form
// login, the GWT-RPC service at /cronometer/app, the CSV export route, and the
// REST food search. Cronometer publishes no API for individuals; every route
// here is one the cronometer.com web app itself calls. Protocol facts were
// cross-checked against jrmycanady/gocronometer (protocol reference only) and
// cphoskins/cronometer-mcp (MIT; payload templates and response layouts are
// ported from it, see NOTICE).
package cronometer

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// GWT-RPC payload templates. {header} is the serialization-policy strong name,
// {nonce} the sesnonce cookie, {user_id} the numeric Cronometer user id.
// Type signatures (name/CRC) are rewritten at call time from the live
// serialization policy when it is available, so a Cronometer deploy that only
// bumps CRCs does not break these calls.
const (
	tplAuthenticate = "7|0|5|https://cronometer.com/cronometer/|{header}|com.cronometer.shared.rpc.CronometerService|" +
		"authenticate|java.lang.Integer/3438268394|1|2|3|4|1|5|5|-300|"

	tplGenerateAuthToken = "7|0|8|https://cronometer.com/cronometer/|{header}|com.cronometer.shared.rpc.CronometerService|" +
		"generateAuthorizationToken|java.lang.String/2004016611|I|com.cronometer.shared.user.AuthScope/2065601159|" +
		"{nonce}|1|2|3|4|4|5|6|6|7|8|{user_id}|3600|7|2|"

	tplLogout = "7|0|6|https://cronometer.com/cronometer/|{header}|com.cronometer.shared.rpc.CronometerService|" +
		"logout|java.lang.String/2004016611|{nonce}|1|2|3|4|1|5|6|"

	tplGetAllMacroSchedules = "7|0|7|https://cronometer.com/cronometer/|{header}|com.cronometer.shared.rpc.CronometerService|" +
		"getAllMacroSchedules|java.lang.String/2004016611|I|{nonce}|1|2|3|4|2|5|6|7|{user_id}|"

	tplGetDailyMacroTargetTemplate = "7|0|8|https://cronometer.com/cronometer/|{header}|com.cronometer.shared.rpc.CronometerService|" +
		"getDailyMacroTargetTemplate|java.lang.String/2004016611|I|com.cronometer.shared.entries.models.Day/782579793|" +
		"{nonce}|1|2|3|4|3|5|6|7|8|{user_id}|7|{day}|{month}|{year}|"

	tplGetMacroTargetTemplates = "7|0|7|https://cronometer.com/cronometer/|{header}|com.cronometer.shared.rpc.CronometerService|" +
		"getMacroTargetTemplates|java.lang.String/2004016611|I|{nonce}|1|2|3|4|2|5|6|7|{user_id}|"

	tplGetRecentBiometrics = "7|0|7|https://cronometer.com/cronometer/|{header}|com.cronometer.shared.rpc.CronometerService|" +
		"getRecentBiometrics|java.lang.String/2004016611|I|{nonce}|1|2|3|4|2|5|6|7|{user_id}|"

	tplGetUserFasts = "7|0|7|https://cronometer.com/cronometer/|{header}|com.cronometer.shared.rpc.CronometerService|" +
		"getUserFasts|java.lang.String/2004016611|I|{nonce}|1|2|3|4|2|5|6|7|{user_id}|"

	tplGetUserFastsForRange = "7|0|8|https://cronometer.com/cronometer/|{header}|com.cronometer.shared.rpc.CronometerService|" +
		"getUserFastsForRange|java.lang.String/2004016611|I|com.cronometer.shared.entries.models.Day/782579793|" +
		"{nonce}|1|2|3|4|4|5|6|7|7|8|{user_id}|7|{start_day}|{start_month}|{start_year}|7|{end_day}|{end_month}|{end_year}|"

	tplGetFastingStats = "7|0|7|https://cronometer.com/cronometer/|{header}|com.cronometer.shared.rpc.CronometerService|" +
		"getFastingStats|java.lang.String/2004016611|I|{nonce}|1|2|3|4|2|5|6|7|{user_id}|"

	tplGetRepeatedItems = "7|0|7|https://cronometer.com/cronometer/|{header}|com.cronometer.shared.rpc.CronometerService|" +
		"getRepeatedItems|java.lang.String/2004016611|I|{nonce}|1|2|3|4|2|5|6|7|{user_id}|"
)

// ReadTemplates lists every GWT payload this CLI sends, by RPC method name.
// Used by `gwt check` to confirm each type signature exists in the live
// serialization policy without logging in.
var ReadTemplates = map[string]string{
	"authenticate":                tplAuthenticate,
	"generateAuthorizationToken":  tplGenerateAuthToken,
	"logout":                      tplLogout,
	"getAllMacroSchedules":        tplGetAllMacroSchedules,
	"getDailyMacroTargetTemplate": tplGetDailyMacroTargetTemplate,
	"getMacroTargetTemplates":     tplGetMacroTargetTemplates,
	"getRecentBiometrics":         tplGetRecentBiometrics,
	"getUserFasts":                tplGetUserFasts,
	"getUserFastsForRange":        tplGetUserFastsForRange,
	"getFastingStats":             tplGetFastingStats,
	"getRepeatedItems":            tplGetRepeatedItems,
}

// typeSigRe matches GWT type signatures such as
// com.cronometer.shared.entries.models.Day/782579793.
var typeSigRe = regexp.MustCompile(`((?:\[L)?(?:com\.cronometer|java)\.[A-Za-z0-9_.$]+;?)/(\d+)`)

// TypeSignatures returns the distinct "type/crc" signatures used by tpl.
func TypeSignatures(tpl string) []string {
	seen := map[string]bool{}
	var out []string
	for _, m := range typeSigRe.FindAllString(tpl, -1) {
		if !seen[m] {
			seen[m] = true
			out = append(out, m)
		}
	}
	return out
}

// renderTemplate substitutes {key} placeholders and refreshes type CRCs from
// the policy map (type name -> full signature) when one is known.
func renderTemplate(tpl string, vars map[string]string, policy map[string]string) string {
	pairs := make([]string, 0, len(vars)*2)
	for k, v := range vars {
		pairs = append(pairs, "{"+k+"}", v)
	}
	out := strings.NewReplacer(pairs...).Replace(tpl)
	if len(policy) > 0 {
		out = typeSigRe.ReplaceAllStringFunc(out, func(sig string) string {
			name := sig[:strings.LastIndex(sig, "/")]
			if live, ok := policy[name]; ok {
				return live
			}
			return sig
		})
	}
	return out
}

// ParsePolicy parses a GWT serialization policy file (<strongname>.gwt.rpc)
// into type name -> "name/crc".
func ParsePolicy(body string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(body, "\n") {
		parts := strings.Split(line, ", ")
		if len(parts) < 6 || strings.HasPrefix(line, "@") {
			continue
		}
		name := strings.TrimSpace(parts[0])
		sig := strings.TrimSpace(parts[5])
		if strings.HasPrefix(sig, name+"/") {
			out[name] = sig
		}
	}
	return out
}

// Token is one value from a GWT-RPC response data section.
type Token struct {
	Kind  byte // 'i' int, 'f' float, 's' string
	Int   int64
	Float float64
	Str   string
}

func (t Token) IsInt() bool   { return t.Kind == 'i' }
func (t Token) IsFloat() bool { return t.Kind == 'f' }
func (t Token) IsStr() bool   { return t.Kind == 's' }

// Number returns the numeric value of an int or float token.
func (t Token) Number() float64 {
	if t.Kind == 'i' {
		return float64(t.Int)
	}
	return t.Float
}

// Response is a decoded //OK GWT-RPC payload.
type Response struct {
	Raw     string
	Tokens  []Token
	Strings []string
}

// ErrNotLoggedIn means Cronometer rejected the session nonce/cookies.
var ErrNotLoggedIn = errors.New("cronometer session is not logged in or has expired")

// ErrIncompatible means the GWT policy/permutation no longer matches the
// deployed web app (Cronometer shipped a new build).
var ErrIncompatible = errors.New("cronometer GWT-RPC policy mismatch (web app was redeployed)")

// RPCChangedError is IncompatibleRemoteServiceException from one method
// while the session is pinned to the live build (re-discovery found nothing
// newer, or retrying on the newer build failed the same way): Cronometer
// removed that method or changed its signature, which a re-login cannot fix
// (2026-12-05: getFood was removed). errors.Is(err, ErrIncompatible) holds.
type RPCChangedError struct {
	Method string
}

func (e *RPCChangedError) Error() string {
	m := e.Method
	if m == "" {
		m = "(unknown method)"
	}
	return fmt.Sprintf("Cronometer removed or changed the GWT-RPC method %s (IncompatibleRemoteServiceException on the current web build)", m)
}

// Is makes errors.Is(err, ErrIncompatible) true.
func (e *RPCChangedError) Is(target error) bool { return target == ErrIncompatible }

// withMethod names the method on an RPCChangedError.
func withMethod(err error, method string) error {
	var rc *RPCChangedError
	if errors.As(err, &rc) && rc.Method == "" {
		rc.Method = method
	}
	return err
}

// RemoteError is a //EX payload that is neither of the sentinel cases.
type RemoteError struct{ Detail string }

func (e *RemoteError) Error() string { return "cronometer GWT-RPC exception: " + e.Detail }

var jsHexEscape = regexp.MustCompile(`\\x([0-9A-Fa-f]{2})`)

// DecodeResponse parses a GWT-RPC response body.
func DecodeResponse(raw string) (*Response, error) {
	raw = strings.TrimSpace(raw)
	switch {
	case strings.HasPrefix(raw, "//EX"):
		return nil, classifyException(raw)
	case !strings.HasPrefix(raw, "//OK["):
		snippet := raw
		if len(snippet) > 120 {
			snippet = snippet[:120]
		}
		return nil, fmt.Errorf("unexpected GWT-RPC response: %q", snippet)
	}
	body := raw[4:]
	body = strings.ReplaceAll(body, "].concat([", ",")
	body = jsHexEscape.ReplaceAllString(body, `\u00$1`)
	dec := json.NewDecoder(bytes.NewReader([]byte(body)))
	dec.UseNumber()
	var arr []any
	if err := dec.Decode(&arr); err != nil {
		return nil, fmt.Errorf("decode GWT-RPC response: %w", err)
	}
	if len(arr) < 3 {
		return nil, fmt.Errorf("GWT-RPC response too short")
	}
	tableAny, ok := arr[len(arr)-3].([]any)
	if !ok {
		return nil, fmt.Errorf("GWT-RPC response has no string table")
	}
	resp := &Response{Raw: raw}
	for _, s := range tableAny {
		str, _ := s.(string)
		resp.Strings = append(resp.Strings, str)
	}
	for _, v := range arr[:len(arr)-3] {
		switch x := v.(type) {
		case json.Number:
			s := x.String()
			if strings.ContainsAny(s, ".eE") {
				f, _ := strconv.ParseFloat(s, 64)
				resp.Tokens = append(resp.Tokens, Token{Kind: 'f', Float: f})
			} else {
				n, err := strconv.ParseInt(s, 10, 64)
				if err != nil {
					f, _ := strconv.ParseFloat(s, 64)
					resp.Tokens = append(resp.Tokens, Token{Kind: 'f', Float: f})
				} else {
					resp.Tokens = append(resp.Tokens, Token{Kind: 'i', Int: n})
				}
			}
		case string:
			resp.Tokens = append(resp.Tokens, Token{Kind: 's', Str: x})
		default:
			resp.Tokens = append(resp.Tokens, Token{Kind: 's', Str: fmt.Sprint(x)})
		}
	}
	return resp, nil
}

func classifyException(raw string) error {
	switch {
	case strings.Contains(raw, "NotLoggedInException"), strings.Contains(raw, "Invalid or expired session"):
		return ErrNotLoggedIn
	case strings.Contains(raw, "IncompatibleRemoteServiceException"):
		return ErrIncompatible
	}
	detail := raw
	if len(detail) > 200 {
		detail = detail[:200]
	}
	return &RemoteError{Detail: detail}
}

// StringAt resolves a 1-based string-table reference.
func (r *Response) StringAt(ref int64) (string, bool) {
	if ref >= 1 && int(ref) <= len(r.Strings) {
		return r.Strings[ref-1], true
	}
	return "", false
}

// TypeIndex returns the 1-based string-table index of the first entry that
// satisfies match, or 0.
func (r *Response) TypeIndex(match func(string) bool) int64 {
	for i, s := range r.Strings {
		if match(s) {
			return int64(i + 1)
		}
	}
	return 0
}

func isTypeString(s string) bool {
	return strings.HasPrefix(s, "com.") || strings.HasPrefix(s, "java.") || strings.HasPrefix(s, "[")
}
