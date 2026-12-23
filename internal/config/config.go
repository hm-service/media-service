// Package config loads the media function's runtime configuration.
package config

import (
	"flag"
	"fmt"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultHost           = ""
	DefaultPort           = "8080"
	DefaultMaxSourceBytes = 256 << 20
	DefaultRequestTimeout = 2 * time.Minute
	DefaultFfmpegPath     = "ffmpeg"
	DefaultFfprobePath    = "ffprobe"
	DefaultTrustedProxies = "127.0.0.1/32,::1/128"
)

// Config is loaded once at startup and read-only afterwards.
type Config struct {
	Addr           string
	AllowedOrigins []string
	CacheDir       string
	FfmpegPath     string
	FfprobePath    string
	MaxSourceBytes int64
	RequestTimeout time.Duration
	TrustedProxies []netip.Prefix
}

// Load reads configuration from the process environment and command-line flags.
// The flags in args override their environment-variable counterparts.
func Load(args ...string) (Config, error) {
	fs := flag.NewFlagSet("media", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	allowedOrigins := fs.String("allowed-origins", os.Getenv("ALLOWED_ORIGINS"), "comma-separated allowed source origins, hostnames, IPs, or CIDRs (env ALLOWED_ORIGINS)")
	host := fs.String("host", envOr("HOST", DefaultHost), "listen host (env HOST)")
	port := fs.String("port", envOr("PORT", DefaultPort), "listen port (env PORT)")
	cacheDir := fs.String("cache-dir", envOr("CACHE_DIR", os.TempDir()), "directory for temporary source files (env CACHE_DIR)")
	maxSourceBytes := fs.String("max-source-bytes", envOr("MAX_SOURCE_BYTES", strconv.FormatInt(DefaultMaxSourceBytes, 10)), "maximum source response size in bytes (env MAX_SOURCE_BYTES)")
	requestTimeout := fs.String("request-timeout", envOr("REQUEST_TIMEOUT", DefaultRequestTimeout.String()), "total download and processing timeout, e.g. 90s (env REQUEST_TIMEOUT)")
	ffmpegPath := fs.String("ffmpeg-path", envOr("FFMPEG_PATH", DefaultFfmpegPath), "ffmpeg executable (env FFMPEG_PATH)")
	ffprobePath := fs.String("ffprobe-path", envOr("FFPROBE_PATH", DefaultFfprobePath), "ffprobe executable (env FFPROBE_PATH)")
	trustedProxies := fs.String("trusted-proxies", envOr("TRUSTED_PROXIES", DefaultTrustedProxies), "comma-separated trusted proxy IPs or CIDRs (env TRUSTED_PROXIES)")
	if err := fs.Parse(args); err != nil {
		return Config{}, err
	}
	if fs.NArg() != 0 {
		return Config{}, fmt.Errorf("unexpected positional arguments: %q", fs.Args())
	}

	var cfg Config
	for _, raw := range strings.Split(*allowedOrigins, ",") {
		if origin := strings.TrimSpace(raw); origin != "" {
			cfg.AllowedOrigins = append(cfg.AllowedOrigins, origin)
		}
	}
	if len(cfg.AllowedOrigins) == 0 {
		return cfg, fmt.Errorf("ALLOWED_ORIGINS / --allowed-origins must contain at least one origin, hostname, IP, or CIDR")
	}

	cfg.CacheDir = strings.TrimSpace(*cacheDir)
	if cfg.CacheDir == "" {
		cfg.CacheDir = os.TempDir()
	}

	cfg.FfmpegPath = strings.TrimSpace(*ffmpegPath)
	if cfg.FfmpegPath == "" {
		cfg.FfmpegPath = DefaultFfmpegPath
	}
	cfg.FfprobePath = strings.TrimSpace(*ffprobePath)
	if cfg.FfprobePath == "" {
		cfg.FfprobePath = DefaultFfprobePath
	}

	hostValue := strings.TrimSpace(*host)
	portValue := strings.TrimSpace(*port)
	addr, err := listenAddr(hostValue, portValue)
	if err != nil {
		return cfg, err
	}
	cfg.Addr = addr

	cfg.MaxSourceBytes = DefaultMaxSourceBytes
	if raw := strings.TrimSpace(*maxSourceBytes); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n <= 0 {
			return cfg, fmt.Errorf("--max-source-bytes / MAX_SOURCE_BYTES must be a positive integer, got %q", raw)
		}
		cfg.MaxSourceBytes = n
	}

	cfg.RequestTimeout = DefaultRequestTimeout
	if raw := strings.TrimSpace(*requestTimeout); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			return cfg, fmt.Errorf("--request-timeout / REQUEST_TIMEOUT must be a positive duration, got %q", raw)
		}
		cfg.RequestTimeout = d
	}

	proxies, err := parseTrustedProxies(*trustedProxies)
	if err != nil {
		return cfg, err
	}
	cfg.TrustedProxies = proxies

	return cfg, nil
}

func listenAddr(host, port string) (string, error) {
	if host != "" && net.ParseIP(host) == nil {
		return "", fmt.Errorf("HOST / --host must be a valid IP address, got %q", host)
	}
	if port == "" {
		port = DefaultPort
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return "", fmt.Errorf("PORT / --port must be an integer in 1..65535, got %q", port)
	}
	return net.JoinHostPort(host, strconv.Itoa(n)), nil
}

func parseTrustedProxies(raw string) ([]netip.Prefix, error) {
	var proxies []netip.Prefix
	for _, entry := range strings.Split(raw, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		if strings.Contains(entry, "/") {
			prefix, err := netip.ParsePrefix(entry)
			if err != nil {
				return nil, fmt.Errorf("TRUSTED_PROXIES / --trusted-proxies: invalid prefix %q", entry)
			}
			proxies = append(proxies, prefix.Masked())
			continue
		}
		addr, err := netip.ParseAddr(entry)
		if err != nil {
			return nil, fmt.Errorf("TRUSTED_PROXIES / --trusted-proxies: invalid address %q", entry)
		}
		addr = addr.Unmap()
		proxies = append(proxies, netip.PrefixFrom(addr, addr.BitLen()))
	}
	return proxies, nil
}

func envOr(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}
