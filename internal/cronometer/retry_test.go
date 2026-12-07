package cronometer

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// All data here is fake.

// flaky answers the first `fail` requests with `status` (or drops the
// connection when status is 0), then a minimal authenticate success.
func flaky(t *testing.T, fail int32, status int) (*Client, *int32) {
	t.Helper()
	var n int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		i := atomic.AddInt32(&n, 1)
		if i <= fail {
			if status == 0 {
				hj, _ := w.(http.Hijacker)
				conn, _, _ := hj.Hijack()
				conn.Close()
				return
			}
			w.WriteHeader(status)
			_, _ = w.Write([]byte("<html>Service Unavailable</html>"))
			return
		}
		_, _ = w.Write([]byte(`//OK[123456,1,["fake-export-token"],0,7]`))
	}))
	t.Cleanup(srv.Close)
	old := readRetryDelay
	readRetryDelay = 5 * time.Millisecond
	t.Cleanup(func() { readRetryDelay = old })
	c := New(5*time.Second, &Session{UserID: "123456", Cookies: map[string]string{}})
	c.BaseURL = srv.URL
	c.limiter = nil
	return c, &n
}

func TestReadRetriedOnceOn503(t *testing.T) {
	c, n := flaky(t, 1, http.StatusServiceUnavailable)
	var hinted bool
	c.OnReadRetry = func(string, error) { hinted = true }
	if _, err := c.DiaryGroupsLive(context.Background()); err != nil {
		t.Fatalf("want success after one retry, got %v", err)
	}
	if *n != 2 || c.Retries != 1 || !hinted {
		t.Fatalf("calls %d retries %d hinted %v", *n, c.Retries, hinted)
	}
}

func TestReadRetriedOnceOnDroppedConnection(t *testing.T) {
	c, n := flaky(t, 1, 0)
	if err := c.Verify(context.Background()); err != nil {
		t.Fatalf("want success after one retry, got %v", err)
	}
	if *n != 2 {
		t.Fatalf("calls %d", *n)
	}
}

func TestReadRetryGivesUpAfterOneAndSaysUnavailable(t *testing.T) {
	c, n := flaky(t, 5, http.StatusBadGateway)
	_, err := c.DiaryGroupsLive(context.Background())
	var ue *UnavailableError
	if !errors.As(err, &ue) || ue.Status != 502 || errors.Is(err, ErrNotLoggedIn) {
		t.Fatalf("want UnavailableError 502, got %v", err)
	}
	if *n != 2 {
		t.Fatalf("want exactly 2 attempts, got %d", *n)
	}
}

func TestWritesNeverRetried(t *testing.T) {
	c, n := flaky(t, 1, http.StatusServiceUnavailable)
	_, err := c.gwtPostBodyRead(context.Background(), false, func() (string, error) { return "write-body", nil })
	var ue *UnavailableError
	if !errors.As(err, &ue) || *n != 1 || c.Retries != 0 {
		t.Fatalf("write: err %v calls %d retries %d", err, *n, c.Retries)
	}
	// Non-read GWT templates are not retried either.
	if isReadTemplate(tplLogout) || !isReadTemplate(tplGenerateAuthToken) || !isReadTemplate(tplAuthenticate) || !isReadTemplate(tplGetRepeatedItems) {
		t.Fatal("read-template allowlist wrong")
	}
	if !IsReadMethod("getDayInfo") || IsReadMethod("addNote") || IsReadMethod("removeServing") {
		t.Fatal("read-method allowlist wrong")
	}
}

func TestNoRetryAfterDeadline(t *testing.T) {
	c, n := flaky(t, 1, http.StatusServiceUnavailable)
	ctx, cancel := context.WithCancel(context.Background())
	c.OnReadRetry = func(string, error) { cancel() } // deadline passes during the pause
	_, err := c.DiaryGroupsLive(ctx)
	if err == nil || *n != 1 {
		t.Fatalf("err %v calls %d", err, *n)
	}
}
