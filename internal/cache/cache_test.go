package cache

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSetGetRoundTrip(t *testing.T) {
	s := New(filepath.Join(t.TempDir(), "c"), time.Minute)
	if _, ok := s.Get("k"); ok {
		t.Fatal("empty cache must miss")
	}
	s.Set("k", json.RawMessage(`{"a":1}`))
	got, ok := s.Get("k")
	if !ok || string(got) != `{"a":1}` {
		t.Fatalf("got %q %v", got, ok)
	}
	if _, ok := s.Get("other"); ok {
		t.Fatal("different key must miss")
	}
	// overwrite
	s.Set("k", json.RawMessage(`[2]`))
	if got, _ := s.Get("k"); string(got) != `[2]` {
		t.Fatalf("overwrite: %q", got)
	}
}

func TestFilesArePrivateAndNamedByHash(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "c")
	s := New(dir, time.Minute)
	s.Set("some/odd key?x=1", json.RawMessage(`1`))
	ents, err := os.ReadDir(dir)
	if err != nil || len(ents) != 1 {
		t.Fatalf("entries: %v %v", ents, err)
	}
	name := ents[0].Name()
	if filepath.Ext(name) != ".json" || len(name) != 16+len(".json") {
		t.Fatalf("file name %q", name)
	}
	if info, _ := ents[0].Info(); info.Mode().Perm() != 0o600 && filepath.Separator == '/' {
		t.Fatalf("mode %v", info.Mode())
	}
}

func TestExpiry(t *testing.T) {
	dir := t.TempDir()
	s := New(dir, time.Hour)
	s.Set("k", json.RawMessage(`1`))
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(s.path("k"), old, old); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Get("k"); ok {
		t.Fatal("entry older than the TTL must miss")
	}
	// a zero TTL expires immediately
	z := New(dir, 0)
	z.Set("z", json.RawMessage(`1`))
	time.Sleep(5 * time.Millisecond)
	if _, ok := z.Get("z"); ok {
		t.Fatal("zero TTL must always miss")
	}
}

func TestClearInvalidates(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "c")
	s := New(dir, time.Minute)
	s.Set("a", json.RawMessage(`1`))
	s.Set("b", json.RawMessage(`2`))
	if err := s.Clear(); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Get("a"); ok {
		t.Fatal("Clear must remove entries")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("dir should be gone: %v", err)
	}
	if err := s.Clear(); err != nil {
		t.Fatalf("Clear on a missing dir: %v", err)
	}
	// still usable afterwards
	s.Set("a", json.RawMessage(`3`))
	if got, ok := s.Get("a"); !ok || string(got) != `3` {
		t.Fatalf("after clear: %q %v", got, ok)
	}
}

func TestCorruptAndUnreadableEntries(t *testing.T) {
	dir := t.TempDir()
	s := New(dir, time.Minute)
	// Get returns the raw bytes without validating them, so a corrupt file
	// is handed back as is; callers decode and treat a failure as a miss.
	if err := os.WriteFile(s.path("bad"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, ok := s.Get("bad")
	if !ok || string(got) != "{not json" {
		t.Fatalf("corrupt entry: %q %v", got, ok)
	}
	var v any
	if json.Unmarshal(got, &v) == nil {
		t.Fatal("test fixture should not be valid JSON")
	}
	// A directory where the entry file should be reads as a miss, not a panic.
	if err := os.Mkdir(s.path("dir"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Get("dir"); ok {
		t.Fatal("unreadable entry must miss")
	}
}

func TestSetUnwritableDirIsSilent(t *testing.T) {
	file := filepath.Join(t.TempDir(), "afile")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Dir is under a regular file, so MkdirAll and WriteFile both fail.
	s := New(filepath.Join(file, "sub"), time.Minute)
	s.Set("k", json.RawMessage(`1`)) // must not panic
	if _, ok := s.Get("k"); ok {
		t.Fatal("nothing should have been stored")
	}
}
