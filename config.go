package main

import (
	"cmp"
	"errors"
	"math"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Addr, BaseURL, Token, DataDir string
	Anonymous                     bool
	MaxStorage, MaxFileSize       int64
	MaxFiles                      int
	DefaultTTL, MaxTTL            time.Duration
}

func loadConfig(getenv func(string) string) (Config, error) {
	c := Config{
		Addr:    cmp.Or(getenv("AFS_ADDR"), ":8080"),
		BaseURL: cmp.Or(getenv("AFS_BASE_URL"), "http://localhost:8080"),
		Token:   getenv("AFS_TOKEN"),
		DataDir: cmp.Or(getenv("AFS_DATA_DIR"), "./data"),
	}
	switch getenv("AFS_ALLOW_ANONYMOUS") {
	case "true":
		c.Anonymous = true
	case "", "false":
		if strings.TrimSpace(c.Token) == "" || strings.ContainsAny(c.Token, " \t\r\n") {
			return Config{}, errors.New("AFS_TOKEN is required and must not contain whitespace")
		}
	default:
		return Config{}, errors.New("AFS_ALLOW_ANONYMOUS must be true or false")
	}
	_, port, err := net.SplitHostPort(c.Addr)
	if err != nil || !validPort(port) {
		return Config{}, errors.New("invalid AFS_ADDR")
	}
	u, err := url.Parse(c.BaseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || strings.ContainsAny(c.BaseURL, "?#") || strings.HasSuffix(u.Host, ":") || (u.Port() != "" && !validPort(u.Port())) {
		return Config{}, errors.New("invalid AFS_BASE_URL")
	}
	c.BaseURL = strings.TrimRight(u.String(), "/")
	c.MaxFileSize, err = parseSize(cmp.Or(getenv("AFS_MAX_FILE_SIZE"), "300MB"))
	if err != nil {
		return Config{}, errors.New("invalid AFS_MAX_FILE_SIZE")
	}
	c.MaxStorage, err = parseSize(cmp.Or(getenv("AFS_MAX_STORAGE"), "10GB"))
	if err != nil {
		return Config{}, errors.New("invalid AFS_MAX_STORAGE")
	}
	n, err := strconv.ParseUint(cmp.Or(getenv("AFS_MAX_FILES"), "10000"), 10, strconv.IntSize-1)
	if err != nil || n == 0 {
		return Config{}, errors.New("invalid AFS_MAX_FILES")
	}
	c.MaxFiles = int(n)
	c.DefaultTTL, err = parseTTL(cmp.Or(getenv("AFS_DEFAULT_TTL"), "24h"))
	if err != nil {
		return Config{}, errors.New("invalid AFS_DEFAULT_TTL")
	}
	c.MaxTTL, err = parseTTL(cmp.Or(getenv("AFS_MAX_TTL"), "168h"))
	if err != nil {
		return Config{}, errors.New("invalid AFS_MAX_TTL")
	}
	if c.DefaultTTL > c.MaxTTL {
		return Config{}, errors.New("AFS_DEFAULT_TTL exceeds AFS_MAX_TTL")
	}
	return c, nil
}

func validPort(s string) bool {
	n, err := strconv.ParseUint(s, 10, 16)
	return err == nil && n != 0
}

func parseTTL(s string) (time.Duration, error) {
	n, err := parseQuantity(s, map[string]int64{"s": int64(time.Second), "m": int64(time.Minute), "h": int64(time.Hour), "d": int64(24 * time.Hour)})
	return time.Duration(n), err
}

func parseSize(s string) (int64, error) {
	return parseQuantity(s, map[string]int64{"": 1, "B": 1, "KB": 1000, "MB": 1_000_000, "GB": 1_000_000_000})
}

func parseQuantity(s string, units map[string]int64) (int64, error) {
	suffix := strings.TrimLeft(s, "0123456789")
	unit := units[suffix]
	n, err := strconv.ParseUint(strings.TrimSuffix(s, suffix), 10, 63)
	if err != nil || n == 0 || unit == 0 || n > math.MaxInt64/uint64(unit) {
		return 0, errors.New("invalid quantity")
	}
	return int64(n) * unit, nil
}
