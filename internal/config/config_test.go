package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// All values here are invented. Every test points HOME and the config
// environment at temp dirs, so the real config is never read.

func isolate(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	for _, k := range []string{
		"CRONOMETER_CONFIG", "CRONOMETER_CONFIG_DIR", "CRONOMETER_HOME",
		"CRONOMETER_USERNAME", "CRONOMETER_PASSWORD", "CRONOMETER_BASE_URL",
		"CRONOMETER_SKIP_TLS_VERIFY", "XDG_CONFIG_HOME", "XDG_DATA_HOME",
		"XDG_STATE_HOME", "XDG_CACHE_HOME", "APPDATA", "LOCALAPPDATA",
	} {
		t.Setenv(k, "")
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	return home
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLoadDefaultsWhenNoFile(t *testing.T) {
	home := isolate(t)
	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.BaseURL != "https://cronometer.com" {
		t.Fatalf("BaseURL = %q", cfg.BaseURL)
	}
	if cfg.CronometerUsername != "" || cfg.CronometerPassword != "" || cfg.AuthHeader() != "" || cfg.SkipTLSVerify {
		t.Fatalf("unexpected non-default values: %+v", cfg)
	}
	if !strings.HasPrefix(cfg.Path, home) || filepath.Base(cfg.Path) != "config.toml" {
		t.Fatalf("Path = %q, want config.toml under the temp home", cfg.Path)
	}
	if cfg.CredentialConfigured() || cfg.StoreScopeCredential() != "" {
		t.Fatal("empty config must not report credentials")
	}
}

func TestLoadExplicitPath(t *testing.T) {
	isolate(t)
	p := filepath.Join(t.TempDir(), "custom.toml")
	writeFile(t, p, "base_url = \"http://127.0.0.1:1\"\nusername = \"fake@example.invalid\"\npassword = \"fake-pass\"\nauth_header = \"Bearer fake\"\nskip_tls_verify = true\n[headers]\nX-Fake = \"1\"\n")
	cfg, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Path != p || cfg.BaseURL != "http://127.0.0.1:1" || cfg.CronometerUsername != "fake@example.invalid" ||
		cfg.CronometerPassword != "fake-pass" || cfg.AuthHeader() != "Bearer fake" || !cfg.SkipTLSVerify || cfg.Headers["X-Fake"] != "1" {
		t.Fatalf("loaded: %+v", cfg)
	}
	if !cfg.CredentialConfigured() || cfg.StoreScopeCredential() != "Bearer fake" {
		t.Fatalf("credential helpers: %v %q", cfg.CredentialConfigured(), cfg.StoreScopeCredential())
	}
}

func TestLoadExplicitMissingFileIsNotAnError(t *testing.T) {
	isolate(t)
	cfg, err := Load(filepath.Join(t.TempDir(), "absent.toml"))
	if err != nil || cfg.BaseURL != "https://cronometer.com" {
		t.Fatalf("missing explicit file: %v %+v", err, cfg)
	}
}

func TestLoadConfigEnvPath(t *testing.T) {
	isolate(t)
	p := filepath.Join(t.TempDir(), "env.toml")
	writeFile(t, p, "base_url = \"http://127.0.0.1:2\"\n")
	t.Setenv("CRONOMETER_CONFIG", p)
	cfg, err := Load("")
	if err != nil || cfg.Path != p || cfg.BaseURL != "http://127.0.0.1:2" {
		t.Fatalf("CRONOMETER_CONFIG: %v %+v", err, cfg)
	}
	// an explicit argument beats the environment
	other := filepath.Join(t.TempDir(), "arg.toml")
	writeFile(t, other, "base_url = \"http://127.0.0.1:3\"\n")
	cfg, err = Load(other)
	if err != nil || cfg.Path != other || cfg.BaseURL != "http://127.0.0.1:3" {
		t.Fatalf("explicit arg: %v %+v", err, cfg)
	}
	// whitespace-only argument counts as unset
	cfg, err = Load("   ")
	if err != nil || cfg.Path != p {
		t.Fatalf("blank arg: %v %+v", err, cfg)
	}
}

func TestLoadInvalidFile(t *testing.T) {
	isolate(t)
	p := filepath.Join(t.TempDir(), "bad.toml")
	writeFile(t, p, "base_url = = nope\n[[[")
	cfg, err := Load(p)
	if err == nil || cfg != nil || !strings.Contains(err.Error(), "parsing") {
		t.Fatalf("invalid explicit file: %v %v", err, cfg)
	}
}

func TestLoadInvalidPrimaryFileInConfigDir(t *testing.T) {
	home := isolate(t)
	t.Setenv("CRONOMETER_HOME", filepath.Join(home, "ch"))
	writeFile(t, filepath.Join(home, "ch", "config", "config.toml"), "username = [")
	if _, err := Load(""); err == nil || !strings.Contains(err.Error(), "parsing") {
		t.Fatalf("want a parse error, got %v", err)
	}
}

func TestLoadDefaultPathUnderHome(t *testing.T) {
	home := isolate(t)
	p := filepath.Join(home, ".config", "cronometer-pp-cli", "config.toml")
	if runtime.GOOS == "linux" {
		writeFile(t, p, "username = \"fake-default\"\n")
		cfg, err := Load("")
		if err != nil || cfg.Path != p || cfg.CronometerUsername != "fake-default" {
			t.Fatalf("default path: %v %+v", err, cfg)
		}
	}
}

func TestLoadLegacyFallback(t *testing.T) {
	home := isolate(t)
	legacy, err := LegacyConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(home, ".config", "cronometer-pp-cli", "config.toml"); legacy != want {
		t.Fatalf("legacy path %q, want %q", legacy, want)
	}
	writeFile(t, legacy, "username = \"fake-legacy\"\n")
	// Move the primary dir elsewhere so the legacy file is the fallback.
	t.Setenv("CRONOMETER_HOME", filepath.Join(home, "elsewhere"))
	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.CronometerUsername != "fake-legacy" {
		t.Fatalf("legacy file not used: %+v", cfg)
	}
	if !strings.HasPrefix(cfg.Path, filepath.Join(home, "elsewhere")) {
		t.Fatalf("Path should stay the primary path, got %q", cfg.Path)
	}
	// A primary file wins over the legacy one.
	writeFile(t, filepath.Join(home, "elsewhere", "config", "config.toml"), "username = \"fake-primary\"\n")
	cfg, err = Load("")
	if err != nil || cfg.CronometerUsername != "fake-primary" {
		t.Fatalf("primary should win: %v %+v", err, cfg)
	}
}

func TestLoadInvalidLegacyFileIsSkipped(t *testing.T) {
	home := isolate(t)
	legacy, _ := LegacyConfigPath()
	writeFile(t, legacy, "username = [")
	t.Setenv("CRONOMETER_HOME", filepath.Join(home, "elsewhere"))
	cfg, err := Load("")
	if err != nil {
		t.Fatalf("a corrupt legacy file must only warn: %v", err)
	}
	if cfg.CronometerUsername != "" || cfg.BaseURL != "https://cronometer.com" {
		t.Fatalf("defaults expected: %+v", cfg)
	}
}

func TestEnvOverrides(t *testing.T) {
	isolate(t)
	p := filepath.Join(t.TempDir(), "c.toml")
	writeFile(t, p, "username = \"file-user\"\npassword = \"file-pass\"\nbase_url = \"http://127.0.0.1:9\"\n")
	t.Setenv("CRONOMETER_USERNAME", "env-user")
	t.Setenv("CRONOMETER_PASSWORD", "env-pass")
	t.Setenv("CRONOMETER_BASE_URL", "http://127.0.0.1:10")
	t.Setenv("CRONOMETER_SKIP_TLS_VERIFY", " Yes ")
	cfg, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.CronometerUsername != "env-user" || cfg.CronometerPassword != "env-pass" || cfg.BaseURL != "http://127.0.0.1:10" || !cfg.SkipTLSVerify {
		t.Fatalf("env overrides: %+v", cfg)
	}
	if cfg.AuthSource != "env:CRONOMETER_PASSWORD" {
		t.Fatalf("AuthSource = %q", cfg.AuthSource)
	}
	if got := cfg.StoreScopeCredential(); got != "username=env-user\npassword=env-pass" {
		t.Fatalf("StoreScopeCredential = %q", got)
	}
}

func TestSkipTLSVerifyValues(t *testing.T) {
	for v, want := range map[string]bool{"1": true, "true": true, "ON": true, "yes": true, "0": false, "no": false, "": false, "maybe": false} {
		isolate(t)
		t.Setenv("CRONOMETER_SKIP_TLS_VERIFY", v)
		cfg, err := Load(filepath.Join(t.TempDir(), "none.toml"))
		if err != nil || cfg.SkipTLSVerify != want {
			t.Fatalf("%q: got %v err %v, want %v", v, cfg.SkipTLSVerify, err, want)
		}
	}
}

func TestUnresolvedMCPBPlaceholderIsIgnored(t *testing.T) {
	isolate(t)
	t.Setenv("CRONOMETER_USERNAME", "${user_config.username}")
	t.Setenv("CRONOMETER_PASSWORD", "${user_config.password}")
	cfg, err := Load(filepath.Join(t.TempDir(), "none.toml"))
	if err != nil || cfg.CronometerUsername != "" || cfg.CronometerPassword != "" || cfg.AuthSource != "" {
		t.Fatalf("placeholder leaked: %v %+v", err, cfg)
	}
}

func TestSaveRoundTripAndPermissions(t *testing.T) {
	isolate(t)
	p := filepath.Join(t.TempDir(), "sub", "dir", "config.toml")
	cfg, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	cfg.CronometerUsername = "saved-user"
	cfg.AuthHeaderVal = "Bearer saved"
	cfg.Headers = map[string]string{"X-Fake": "2"}
	if err := cfg.save(); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(p)
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("file mode: %v %v", info, err)
		}
	}
	back, err := Load(p)
	if err != nil || back.CronometerUsername != "saved-user" || back.AuthHeader() != "Bearer saved" || back.Headers["X-Fake"] != "2" {
		t.Fatalf("round trip: %v %+v", err, back)
	}
}

func TestSaveDoesNotPersistEnvOverrides(t *testing.T) {
	isolate(t)
	p := filepath.Join(t.TempDir(), "c.toml")
	writeFile(t, p, "username = \"file-user\"\npassword = \"file-pass\"\n")
	t.Setenv("CRONOMETER_USERNAME", "env-user")
	t.Setenv("CRONOMETER_PASSWORD", "env-pass")
	t.Setenv("CRONOMETER_SKIP_TLS_VERIFY", "1")
	cfg, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	cfg.AuthHeaderVal = "Bearer new"
	if err := cfg.save(); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(p)
	text := string(data)
	if strings.Contains(text, "env-user") || strings.Contains(text, "env-pass") || strings.Contains(text, "skip_tls_verify = true") {
		t.Fatalf("env values were written to disk:\n%s", text)
	}
	if !strings.Contains(text, "file-user") || !strings.Contains(text, "file-pass") || !strings.Contains(text, "Bearer new") {
		t.Fatalf("file values lost:\n%s", text)
	}
}

func TestSnapshotIsolation(t *testing.T) {
	c := &Config{Headers: map[string]string{"A": "1"}}
	c.snapshotFileConfig()
	c.Headers["A"] = "changed"
	if c.fileConfig.Headers["A"] != "1" {
		t.Fatal("snapshot shares the Headers map with the live config")
	}
	if cloneStringMap(nil) != nil {
		t.Fatal("nil map must stay nil")
	}
}

func TestUpdateFileConfigField(t *testing.T) {
	c := &Config{}
	c.snapshotFileConfig()
	c.AuthHeaderVal, c.CronometerUsername, c.CronometerPassword = "h", "u", "p"
	for _, f := range []string{"AuthHeaderVal", "CronometerUsername", "CronometerPassword", "Other"} {
		c.updateFileConfigField(f)
	}
	if c.fileConfig.AuthHeaderVal != "h" || c.fileConfig.CronometerUsername != "u" || c.fileConfig.CronometerPassword != "p" {
		t.Fatalf("snapshot not updated: %+v", c.fileConfig)
	}
	// an env-overridden field is left alone
	c.markEnvOverride("CronometerUsername")
	c.CronometerUsername = "other"
	c.updateFileConfigField("CronometerUsername")
	if c.fileConfig.CronometerUsername != "u" {
		t.Fatal("env-overridden field must not update the snapshot")
	}
	// no snapshot: no panic
	(&Config{}).updateFileConfigField("AuthHeaderVal")
}

func TestNilAndEmptyCredentialHelpers(t *testing.T) {
	var c *Config
	if c.StoreScopeCredential() != "" || c.CredentialConfigured() {
		t.Fatal("nil config must report nothing")
	}
	c2 := &Config{CronometerUsername: "u"}
	if c2.StoreScopeCredential() != "username=u" || c2.CredentialConfigured() {
		t.Fatalf("username only: %q %v", c2.StoreScopeCredential(), c2.CredentialConfigured())
	}
}
