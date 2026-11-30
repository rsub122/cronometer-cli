package cronometer

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Session is everything persisted between invocations. It never contains the
// password. It does contain live session cookies (sesnonce etc.), so the file
// is written 0600 inside a 0700 directory and must be treated as a secret.
type Session struct {
	Version     int               `json:"version"`
	UserID      string            `json:"user_id"`
	AccountHint string            `json:"account_hint,omitempty"` // masked email, e.g. u***@example.com
	Cookies     map[string]string `json:"cookies"`
	GWT         GWTInfo           `json:"gwt"`
	DiaryGroups []DiaryGroup      `json:"diary_groups,omitempty"`
	// DiaryGroupsReadAt is when the diary-group settings were last read
	// (login or diary-groups --live). Zero means never: writes read them
	// before resolving --meal instead of assuming the default layout.
	DiaryGroupsReadAt time.Time `json:"diary_groups_read_at,omitempty"`
	// DiaryGroupsUnreadable lists DGnn keys that were present but unreadable.
	DiaryGroupsUnreadable []string `json:"diary_groups_unreadable,omitempty"`
	// DeviceGroup is the account's DIDEVIMP setting, when present.
	DeviceGroup  *int      `json:"device_group,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
	LastUsedAt   time.Time `json:"last_used_at"`
	LastVerified time.Time `json:"last_verified_at,omitempty"`
}

// GWTInfo pins the web-app build the session was negotiated against.
type GWTInfo struct {
	Permutation  string            `json:"permutation"`
	PolicyHeader string            `json:"policy_header"`
	Policy       map[string]string `json:"policy,omitempty"` // type name -> name/crc
	DiscoveredAt time.Time         `json:"discovered_at"`
}

// ErrNoSession means `auth login` has not been run (or `auth logout` was).
var ErrNoSession = errors.New("not logged in to Cronometer")

// SessionPath returns <configDir>/session.json.
func SessionPath(configDir string) string { return filepath.Join(configDir, "session.json") }

// LoadSession reads the session file, refusing group/world-readable files.
func LoadSession(path string) (*Session, error) {
	st, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNoSession
	}
	if err != nil {
		return nil, err
	}
	if st.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("refusing to use %s: permissions %v are too open (want 0600); fix with chmod 600 or run auth logout", path, st.Mode().Perm())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var s Session
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("session file %s is corrupt: %w", path, err)
	}
	if s.UserID == "" || len(s.Cookies) == 0 {
		return nil, ErrNoSession
	}
	return &s, nil
}

// SaveSession writes the session atomically with 0600 permissions.
func SaveSession(path string, s *Session) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	s.Version = 1
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".session-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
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
	return os.Rename(tmpName, path)
}

// DeleteSession removes the session file; a missing file is not an error.
func DeleteSession(path string) error {
	err := os.Remove(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// MaskEmail turns "user@example.com" into "u***@example.com".
func MaskEmail(email string) string {
	at := strings.LastIndex(email, "@")
	if at <= 0 {
		if email == "" {
			return ""
		}
		return email[:1] + "***"
	}
	return email[:1] + "***" + email[at:]
}

// CookieNames lists cookie names (never values) for status output.
func (s *Session) CookieNames() []string {
	out := make([]string, 0, len(s.Cookies))
	for k := range s.Cookies {
		out = append(out, k)
	}
	sortStrings(out)
	return out
}

// SetDiaryGroupLayout stores a freshly read diary-group layout.
func (s *Session) SetDiaryGroupLayout(l DiaryGroupLayout, at time.Time) {
	s.DiaryGroups = l.Groups
	s.DiaryGroupsUnreadable = l.Unreadable
	s.DeviceGroup = l.DeviceGroup
	s.DiaryGroupsReadAt = at.UTC()
}
