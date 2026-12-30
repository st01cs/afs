package main

import (
	"encoding/base64"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func diskConfig(t *testing.T) Config {
	return Config{DataDir: t.TempDir(), MaxStorage: 20, MaxFileSize: 10, MaxFiles: 4}
}
func diskStore(t *testing.T, c Config) *Store {
	t.Helper()
	s, err := openStore(c)
	if err != nil {
		t.Fatal(err)
	}
	return s
}
func diskUpload(t *testing.T, s *Store, data string) *upload {
	t.Helper()
	u, err := s.begin()
	if err != nil {
		t.Fatal(err)
	}
	if err = u.write(strings.NewReader(data)); err != nil {
		u.abort()
		t.Fatal(err)
	}
	return u
}
func diskShare(t *testing.T, s *Store, once bool) (string, string, time.Time) {
	t.Helper()
	u := diskUpload(t, s, "abc")
	defer u.abort()
	id, token, expires, err := u.publish("名字 a", time.Hour, once)
	if err != nil {
		t.Fatal(err)
	}
	return id, token, expires
}
func checkDiskBody(t *testing.T, d *download) {
	t.Helper()
	data, err := io.ReadAll(d.File)
	if err != nil || string(data) != "abc" {
		t.Fatalf("read %q: %v", data, err)
	}
	if err = d.Close(); err != nil {
		t.Fatal(err)
	}
}
func TestStoreRestart(t *testing.T) {
	c := diskConfig(t)
	s := diskStore(t, c)
	id, token, expires := diskShare(t, s, false)
	other, key, _ := diskShare(t, s, true)
	if id == other || key == token {
		t.Fatal("reused capability")
	}
	for value, n := range map[string]int{id: 16, token: 32} {
		b, err := base64.RawURLEncoding.DecodeString(value)
		if err != nil || len(b) != n {
			t.Fatal("invalid capability")
		}
	}
	meta, err := os.ReadFile(filepath.Join(c.DataDir, "active", id, "meta.json"))
	if err != nil || strings.Contains(string(meta), token) {
		t.Fatal("missing metadata or exposed credential")
	}
	d, err := s.open(other, false, false)
	if err != nil {
		t.Fatal(err)
	}
	defer d.File.Close()
	diskUpload(t, s, "unfinished")
	s = diskStore(t, c)
	for _, dir := range []string{"tmp", "consumed"} {
		entries, err := os.ReadDir(filepath.Join(c.DataDir, dir))
		if err != nil || len(entries) != 0 {
			t.Fatalf("stale %s: %v", dir, err)
		}
	}
	alias := strings.ToUpper(id)
	if alias == id {
		alias = strings.ToLower(id)
	}
	for _, bad := range []string{other, alias, "../active/" + id} {
		if _, err = s.open(bad, false, false); err != errMissing {
			t.Fatalf("bad ID: %v", err)
		}
	}
	if err = s.revoke(id, key); err != errUnauthorized {
		t.Fatal(err)
	}
	for range 2 {
		d, err := s.open(id, false, true)
		if err != nil {
			t.Fatal(err)
		}
		if d.Once || d.Size != 3 || d.Name != "名字 a" || !expires.Equal(d.Expires) {
			t.Fatal("metadata changed")
		}
		checkDiskBody(t, d)
	}
	if err = s.revoke(id, token); err != nil {
		t.Fatal(err)
	}
}
func TestStoreSingleClaim(t *testing.T) {
	s := diskStore(t, diskConfig(t))
	id, _, _ := diskShare(t, s, true)
	for range 2 {
		d, err := s.open(id, true, false)
		if err != nil {
			t.Fatal(err)
		}
		d.Close()
	}
	if _, err := s.open(id, false, true); err != errRange {
		t.Fatal(err)
	}
	results := make(chan error, 100)
	for range 100 {
		go func() {
			d, err := s.open(id, false, false)
			if err == nil {
				err = d.Close()
			}
			results <- err
		}()
	}
	wins := 0
	for range 100 {
		switch err := <-results; err {
		case nil:
			wins++
		case errMissing:
		default:
			t.Fatal(err)
		}
	}
	if wins != 1 {
		t.Fatalf("%d claims", wins)
	}
}
func TestStoreHeldQuota(t *testing.T) {
	for _, once := range []bool{false, true} {
		c := diskConfig(t)
		c.MaxFiles = 1
		s := diskStore(t, c)
		id, token, _ := diskShare(t, s, once)
		d, err := s.open(id, false, false)
		if err != nil {
			t.Fatal(err)
		}
		if !once {
			if err = s.revoke(id, token); err != nil {
				t.Fatal(err)
			}
		}
		s.cleanup()
		if _, err = s.open(id, false, false); err != errMissing {
			t.Fatal(err)
		}
		if _, err = s.begin(); err != errFull {
			t.Fatal(err)
		}
		checkDiskBody(t, d)
		diskShare(t, s, false)
	}
}
func TestStoreStreamingQuota(t *testing.T) {
	c := diskConfig(t)
	c.MaxStorage = 10
	s := diskStore(t, c)
	a := diskUpload(t, s, "abc")
	b, err := s.begin()
	if err != nil {
		t.Fatal(err)
	}
	if err = b.write(strings.NewReader("12345678")); err != errFull {
		t.Fatal(err)
	}
	b.abort()
	a.abort()
	for _, want := range []error{errLarge, io.ErrUnexpectedEOF} {
		u, err := s.begin()
		if err != nil {
			t.Fatal(err)
		}
		var r io.Reader = strings.NewReader("12345678901")
		if want == io.ErrUnexpectedEOF {
			pr, pw := io.Pipe()
			go func() { pw.Write([]byte("abc")); pw.CloseWithError(want) }()
			r = pr
		}
		if err = u.write(r); !errors.Is(err, want) {
			t.Fatalf("got %v want %v", err, want)
		}
		u.abort()
	}
	diskUpload(t, s, "1234567890").abort()
}

func TestStoreSafeRecovery(t *testing.T) {
	for _, state := range []string{"tmp", "consumed", "active"} {
		t.Run(state, func(t *testing.T) {
			c := diskConfig(t)
			target := t.TempDir()
			sentinel := filepath.Join(target, "keep")
			if err := os.WriteFile(sentinel, nil, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, filepath.Join(c.DataDir, state)); err != nil {
				t.Fatal(err)
			}
			if _, err := openStore(c); err == nil {
				t.Error("accepted symlink")
			}
			if _, err := os.Stat(sentinel); err != nil {
				t.Fatal(err)
			}
		})
	}
	for _, state := range []string{"tmp", "consumed"} {
		c := diskConfig(t)
		dir := filepath.Join(c.DataDir, state, "upload-123")
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		sentinel := filepath.Join(dir, "keep")
		if err := os.WriteFile(sentinel, nil, 0600); err != nil {
			t.Fatal(err)
		}
		openStore(c)
		if _, err := os.Stat(sentinel); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStoreCleanupRetry(t *testing.T) {
	c := diskConfig(t)
	c.MaxFiles = 1
	s := diskStore(t, c)
	id, token, _ := diskShare(t, s, true)
	d, err := s.open(id, false, false)
	if err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(c.DataDir, "consumed", id, "private-sentinel")
	if err := os.WriteFile(sentinel, nil, 0600); err != nil {
		t.Fatal(err)
	}
	old := slog.Default()
	defer slog.SetDefault(old)
	var log strings.Builder
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	if err = d.Close(); err != nil {
		t.Fatal(err)
	}
	if log.Len() == 0 {
		t.Fatal("cleanup failure not logged")
	}
	for _, secret := range []string{id, token, "private-sentinel", c.DataDir, "名字 a"} {
		if strings.Contains(log.String(), secret) {
			t.Fatal("cleanup leaked private data")
		}
	}
	if _, err = s.begin(); err != errFull {
		t.Fatal(err)
	}
	if err = os.Remove(sentinel); err != nil {
		t.Fatal(err)
	}
	s.cleanup()
	diskShare(t, s, false)
}

func TestStoreConcurrentQuota(t *testing.T) {
	c := diskConfig(t)
	c.MaxStorage = 3
	s := diskStore(t, c)
	results := make(chan error, c.MaxFiles)
	for range c.MaxFiles {
		u, err := s.begin()
		if err != nil {
			t.Fatal(err)
		}
		defer u.abort()
		go func() { results <- u.write(strings.NewReader("abc")) }()
	}
	wins := 0
	for range c.MaxFiles {
		switch err := <-results; err {
		case nil:
			wins++
		case errFull:
		default:
			t.Fatal(err)
		}
	}
	if wins != 1 {
		t.Fatalf("accepted %d uploads", wins)
	}
}

func TestStoreExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := diskConfig(t)
		c.MaxStorage = 3
		s := diskStore(t, c)
		id, token, _ := diskShare(t, s, false)
		d, err := s.open(id, false, false)
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Hour)
		if _, err = s.open(id, false, false); err != errMissing {
			t.Fatal(err)
		}
		if err = s.revoke(id, token); err != errMissing {
			t.Fatal(err)
		}
		s.cleanup()
		u, err := s.begin()
		if err != nil {
			t.Fatal(err)
		}
		if err = u.write(strings.NewReader("a")); err != errFull {
			t.Fatal(err)
		}
		u.abort()
		checkDiskBody(t, d)
		diskShare(t, s, false)
	})
}

func TestStoreRevokeClaimRace(t *testing.T) {
	s := diskStore(t, diskConfig(t))
	for range 20 {
		id, token, _ := diskShare(t, s, true)
		revoked := make(chan error, 1)
		go func() { revoked <- s.revoke(id, token) }()
		d, claimErr := s.open(id, false, false)
		revokeErr := <-revoked
		switch {
		case claimErr == nil && revokeErr == errMissing:
			checkDiskBody(t, d)
		case claimErr == errMissing && revokeErr == nil:
		default:
			t.Fatalf("claim %v, revoke %v", claimErr, revokeErr)
		}
	}
}
