package config

import (
	"errors"
	"flag"
	"net/netip"
	"os"
	"slices"
	"testing"
	"time"
)

func setCleanEnv(t *testing.T) {
	t.Helper()
	t.Setenv("ALLOWED_ORIGINS", "http://source.test, https://images.test:8443")
	t.Setenv("HOST", "")
	t.Setenv("PORT", "")
	t.Setenv("CACHE_DIR", "")
	t.Setenv("MAX_SOURCE_BYTES", "")
	t.Setenv("REQUEST_TIMEOUT", "")
	t.Setenv("FFMPEG_PATH", "")
	t.Setenv("FFPROBE_PATH", "")
	t.Setenv("TRUSTED_PROXIES", "")
}

func TestLoadDefaults(t *testing.T) {
	setCleanEnv(t)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !slices.Equal(cfg.AllowedOrigins, []string{"http://source.test", "https://images.test:8443"}) {
		t.Fatalf("AllowedOrigins = %#v", cfg.AllowedOrigins)
	}
	if cfg.Addr != ":8080" {
		t.Fatalf("Addr = %q, want :8080", cfg.Addr)
	}
	if cfg.CacheDir != os.TempDir() {
		t.Fatalf("CacheDir = %q, want %q", cfg.CacheDir, os.TempDir())
	}
	if cfg.MaxSourceBytes != DefaultMaxSourceBytes {
		t.Fatalf("MaxSourceBytes = %d", cfg.MaxSourceBytes)
	}
	if cfg.RequestTimeout != DefaultRequestTimeout {
		t.Fatalf("RequestTimeout = %v", cfg.RequestTimeout)
	}
	if cfg.FfmpegPath != DefaultFfmpegPath || cfg.FfprobePath != DefaultFfprobePath {
		t.Fatalf("tool paths = %q, %q", cfg.FfmpegPath, cfg.FfprobePath)
	}
	wantProxies := []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32"), netip.MustParsePrefix("::1/128")}
	if !slices.Equal(cfg.TrustedProxies, wantProxies) {
		t.Fatalf("TrustedProxies = %v, want %v", cfg.TrustedProxies, wantProxies)
	}
}

func TestLoadEnvOverrides(t *testing.T) {
	setCleanEnv(t)
	t.Setenv("ALLOWED_ORIGINS", "http://env.test")
	t.Setenv("HOST", "127.0.0.1")
	t.Setenv("PORT", "9090")
	cacheDir := t.TempDir()
	t.Setenv("CACHE_DIR", cacheDir)
	t.Setenv("MAX_SOURCE_BYTES", "12345")
	t.Setenv("REQUEST_TIMEOUT", "7s")
	t.Setenv("FFMPEG_PATH", "/opt/ffmpeg")
	t.Setenv("FFPROBE_PATH", "/opt/ffprobe")
	t.Setenv("TRUSTED_PROXIES", "192.0.2.10, 2001:db8::/32")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !slices.Equal(cfg.AllowedOrigins, []string{"http://env.test"}) {
		t.Fatalf("AllowedOrigins = %#v", cfg.AllowedOrigins)
	}
	if cfg.Addr != "127.0.0.1:9090" || cfg.MaxSourceBytes != 12345 || cfg.RequestTimeout != 7*time.Second {
		t.Fatalf("unexpected config: %+v", cfg)
	}
	if cfg.CacheDir != cacheDir {
		t.Fatalf("CacheDir = %q, want %q", cfg.CacheDir, cacheDir)
	}
	if cfg.FfmpegPath != "/opt/ffmpeg" || cfg.FfprobePath != "/opt/ffprobe" {
		t.Fatalf("tool paths = %q, %q", cfg.FfmpegPath, cfg.FfprobePath)
	}
	if len(cfg.TrustedProxies) != 2 || cfg.TrustedProxies[0].String() != "192.0.2.10/32" || cfg.TrustedProxies[1].String() != "2001:db8::/32" {
		t.Fatalf("TrustedProxies = %v", cfg.TrustedProxies)
	}
}

func TestLoadCLIOverridesEnv(t *testing.T) {
	setCleanEnv(t)
	t.Setenv("ALLOWED_ORIGINS", "http://env.test")
	t.Setenv("HOST", "127.0.0.1")
	t.Setenv("PORT", "9090")
	envCacheDir := t.TempDir()
	cliCacheDir := t.TempDir()
	t.Setenv("CACHE_DIR", envCacheDir)
	t.Setenv("MAX_SOURCE_BYTES", "12345")
	t.Setenv("REQUEST_TIMEOUT", "7s")
	t.Setenv("FFMPEG_PATH", "/env/ffmpeg")
	t.Setenv("FFPROBE_PATH", "/env/ffprobe")
	t.Setenv("TRUSTED_PROXIES", "192.0.2.10")

	cfg, err := Load(
		"--allowed-origins", "https://cli.test, http://cli2.test",
		"--host", "0.0.0.0", "--port", "9091",
		"--cache-dir", cliCacheDir,
		"--max-source-bytes", "54321", "--request-timeout", "9s",
		"--ffmpeg-path", "/cli/ffmpeg", "--ffprobe-path", "/cli/ffprobe",
		"--trusted-proxies", "198.51.100.0/24, 2001:db8::1",
	)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !slices.Equal(cfg.AllowedOrigins, []string{"https://cli.test", "http://cli2.test"}) {
		t.Fatalf("AllowedOrigins = %#v", cfg.AllowedOrigins)
	}
	if cfg.Addr != "0.0.0.0:9091" || cfg.MaxSourceBytes != 54321 || cfg.RequestTimeout != 9*time.Second {
		t.Fatalf("unexpected config: %+v", cfg)
	}
	if cfg.CacheDir != cliCacheDir {
		t.Fatalf("CacheDir = %q, want CLI value %q", cfg.CacheDir, cliCacheDir)
	}
	if cfg.FfmpegPath != "/cli/ffmpeg" || cfg.FfprobePath != "/cli/ffprobe" {
		t.Fatalf("tool paths = %q, %q", cfg.FfmpegPath, cfg.FfprobePath)
	}
	if len(cfg.TrustedProxies) != 2 || cfg.TrustedProxies[0].String() != "198.51.100.0/24" || cfg.TrustedProxies[1].String() != "2001:db8::1/128" {
		t.Fatalf("TrustedProxies = %v", cfg.TrustedProxies)
	}
}

func TestLoadCLIOnlyAllowedOrigins(t *testing.T) {
	setCleanEnv(t)
	t.Setenv("ALLOWED_ORIGINS", "")

	cfg, err := Load("--allowed-origins", "https://cli.test")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !slices.Equal(cfg.AllowedOrigins, []string{"https://cli.test"}) {
		t.Fatalf("AllowedOrigins = %#v", cfg.AllowedOrigins)
	}
}

func TestLoadCLIOverridesInvalidEnv(t *testing.T) {
	setCleanEnv(t)
	t.Setenv("MAX_SOURCE_BYTES", "bad")
	t.Setenv("REQUEST_TIMEOUT", "bad")

	cfg, err := Load("--max-source-bytes", "42", "--request-timeout", "2s")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.MaxSourceBytes != 42 || cfg.RequestTimeout != 2*time.Second {
		t.Fatalf("unexpected config: %+v", cfg)
	}
}

func TestLoadIgnoresAddrEnv(t *testing.T) {
	setCleanEnv(t)
	t.Setenv("ADDR", "0.0.0.0:9999")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Addr != ":8080" {
		t.Fatalf("Addr = %q, want ignored ADDR environment and :8080", cfg.Addr)
	}
}

func TestLoadRejectsBadValues(t *testing.T) {
	cases := []struct {
		name string
		key  string
		val  string
	}{
		{"max bytes zero", "MAX_SOURCE_BYTES", "0"},
		{"max bytes text", "MAX_SOURCE_BYTES", "lots"},
		{"timeout zero", "REQUEST_TIMEOUT", "0s"},
		{"timeout text", "REQUEST_TIMEOUT", "later"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			setCleanEnv(t)
			t.Setenv(c.key, c.val)
			if _, err := Load(); err == nil {
				t.Fatalf("Load accepted %s=%q", c.key, c.val)
			}
		})
	}
}

func TestLoadRejectsBadFlags(t *testing.T) {
	cases := [][]string{
		{"--max-source-bytes", "0"},
		{"--request-timeout", "0s"},
		{"positional"},
	}
	for _, args := range cases {
		setCleanEnv(t)
		if _, err := Load(args...); err == nil {
			t.Fatalf("Load(%q) succeeded", args)
		}
	}
}

func TestLoadRejectsBadTrustedProxies(t *testing.T) {
	for _, raw := range []string{"not-an-ip", "127.0.0.1/99"} {
		t.Run(raw, func(t *testing.T) {
			setCleanEnv(t)
			t.Setenv("TRUSTED_PROXIES", raw)
			if _, err := Load(); err == nil {
				t.Fatalf("Load accepted TRUSTED_PROXIES=%q", raw)
			}
		})
	}
}

func TestLoadHelp(t *testing.T) {
	setCleanEnv(t)
	if _, err := Load("--help"); !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("Load(--help) error = %v, want flag.ErrHelp", err)
	}
}

func TestLoadRequiresAllowedOrigins(t *testing.T) {
	setCleanEnv(t)
	t.Setenv("ALLOWED_ORIGINS", " , ")
	if _, err := Load(); err == nil {
		t.Fatal("Load accepted an empty ALLOWED_ORIGINS")
	}
}

func TestLoadValidatesHostAndPort(t *testing.T) {
	cases := []struct {
		name, key, value string
	}{
		{"host name", "HOST", "localhost"},
		{"host malformed", "HOST", "999.0.0.1"},
		{"host multiple", "HOST", "127.0.0.1,::1"},
		{"port zero", "PORT", "0"},
		{"port high", "PORT", "65536"},
		{"port text", "PORT", "http"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setCleanEnv(t)
			t.Setenv(tc.key, tc.value)
			if _, err := Load(); err == nil {
				t.Fatalf("Load accepted %s=%q", tc.key, tc.value)
			}
		})
	}

	setCleanEnv(t)
	t.Setenv("HOST", "localhost")
	t.Setenv("PORT", "0")
	cfg, err := Load("--host", "::1", "--port", "9090")
	if err != nil {
		t.Fatalf("Load with CLI host/port override: %v", err)
	}
	if cfg.Addr != "[::1]:9090" {
		t.Fatalf("Addr = %q, want [::1]:9090", cfg.Addr)
	}
}
