package cronometer

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func mobileServer(t *testing.T, handler func(body map[string]any) map[string]any) *MobileClient {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Fatalf("bad body: %v", err)
		}
		if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
			t.Errorf("content-type %q", ct)
		}
		_ = json.NewEncoder(w).Encode(handler(body))
	}))
	t.Cleanup(srv.Close)
	m := NewMobile(0)
	m.BaseURL = srv.URL
	return m
}

func TestMobileLoginTwoStep(t *testing.T) {
	const email, pw = "someone@example.com", "hunter2-secret"
	m := mobileServer(t, func(b map[string]any) map[string]any {
		if b["timezone"] != nil {
			t.Errorf("timezone must be null, got %v", b["timezone"])
		}
		if b["password"] != pw || b["email"] != email {
			t.Errorf("credentials not sent")
		}
		if b["userCode"] == nil {
			return map[string]any{"result": "FAIL", "error": "Two-factor code sent to someone@example.com"}
		}
		if b["userCode"] != "123456" {
			return map[string]any{"result": "FAIL", "error": "Invalid verification code"}
		}
		return map[string]any{"result": "SUCCESS", "id": 42.0, "sessionKey": "sk-secret", "timezone": "America/New_York"}
	})
	ctx := context.Background()
	_, ch, err := m.MobileLogin(ctx, email, pw, "")
	if !errors.Is(err, ErrSecondFactor) || ch == nil {
		t.Fatalf("want second factor, got %v", err)
	}
	if strings.Contains(ch.ServerMessage, email) || !strings.Contains(ch.ServerMessage, "s***@example.com") {
		t.Fatalf("message not masked: %q", ch.ServerMessage)
	}
	dir := t.TempDir()
	pp := MobilePendingPath(dir)
	if err := SaveMobileChallenge(pp, ch); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(pp); st.Mode().Perm() != 0o600 {
		t.Fatalf("pending mode %v", st.Mode().Perm())
	}
	data, _ := os.ReadFile(pp)
	if strings.Contains(string(data), pw) || strings.Contains(string(data), email) {
		t.Fatal("pending file leaks credentials")
	}
	if _, _, err := m.MobileLogin(ctx, email, pw, "000000"); err == nil {
		t.Fatal("wrong code accepted")
	}
	s, _, err := m.MobileLogin(ctx, email, pw, "123456")
	if err != nil || s.UserID != 42 || s.SessionKey != "sk-secret" {
		t.Fatalf("login: %v %+v", err, s)
	}
	sp := MobileSessionPath(dir)
	if err := SaveMobileSession(sp, s); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(sp)
	if strings.Contains(string(data), pw) || strings.Contains(string(data), email) {
		t.Fatal("session file leaks credentials")
	}
	if got, err := LoadMobileSession(sp); err != nil || got.UserID != 42 {
		t.Fatalf("load: %v", err)
	}
	os.Chmod(sp, 0o644)
	if _, err := LoadMobileSession(sp); err == nil {
		t.Fatal("loaded world-readable session")
	}
	_ = filepath.Base(sp)
}

func TestMobileLoginBadPassword(t *testing.T) {
	m := mobileServer(t, func(b map[string]any) map[string]any {
		return map[string]any{"result": "FAIL", "error": "Invalid email or password", "errorCode": 3.0}
	})
	_, ch, err := m.MobileLogin(context.Background(), "a@b.co", "x", "")
	var le *MobileLoginError
	if !errors.As(err, &le) || le.Kind != "credentials" || ch != nil {
		t.Fatalf("got %v %v", err, ch)
	}
	if strings.Contains(err.Error(), "a@b.co") {
		t.Fatal("email leaked in error")
	}
}

func TestMobileGetMyFoodsSendsAuth(t *testing.T) {
	m := mobileServer(t, func(b map[string]any) map[string]any {
		a, _ := b["auth"].(map[string]any)
		if a["token"] != "sk" || a["userId"] != 7.0 || a["api"] != 3.0 {
			t.Errorf("auth block %v", a)
		}
		return map[string]any{"foods": []any{}}
	})
	if _, err := m.GetMyFoods(context.Background(), &MobileSession{UserID: 7, SessionKey: "sk"}); err != nil {
		t.Fatal(err)
	}
}

func TestMobileFailKeepsReason(t *testing.T) {
	m := mobileServer(t, func(b map[string]any) map[string]any {
		return map[string]any{"result": "FAIL", "error": "Food name must not be empty"}
	})
	_, err := m.requestV2(context.Background(), &MobileSession{UserID: 7, SessionKey: "sk"}, "/api/v2/add_food", map[string]any{"name": ""}, false)
	var ae *MobileAPIError
	if !errors.As(err, &ae) || !ae.Rejected || !strings.Contains(err.Error(), "Food name must not be empty") {
		t.Fatalf("want rejected MobileAPIError with reason, got %T %v", err, err)
	}
	var le *MobileLoginError
	if errors.As(err, &le) {
		t.Fatal("validation reject must not be labelled a session failure")
	}
}

func TestMobileFailSessionReason(t *testing.T) {
	m := mobileServer(t, func(b map[string]any) map[string]any {
		return map[string]any{"result": "FAIL", "error": "Session expired"}
	})
	_, err := m.GetMyFoods(context.Background(), &MobileSession{UserID: 7, SessionKey: "sk"})
	var le *MobileLoginError
	if !errors.As(err, &le) || le.Kind != "session" || !strings.Contains(err.Error(), "Session expired") {
		t.Fatalf("want session MobileLoginError with reason, got %T %v", err, err)
	}
}

func TestMobileFailNoReason(t *testing.T) {
	m := mobileServer(t, func(b map[string]any) map[string]any {
		return map[string]any{"result": "FAIL"}
	})
	_, err := m.requestV2(context.Background(), &MobileSession{UserID: 7, SessionKey: "sk"}, "/api/v2/add_food", map[string]any{}, false)
	var ae *MobileAPIError
	if !errors.As(err, &ae) || !ae.Rejected || ae.Endpoint != "/api/v2/add_food" {
		t.Fatalf("got %T %v", err, err)
	}
}
