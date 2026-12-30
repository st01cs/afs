package main

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

var (
	errFull         = errors.New("storage full")
	errLarge        = errors.New("file too large")
	errMissing      = errors.New("share not found")
	errUnauthorized = errors.New("unauthorized")
	errRange        = errors.New("range not allowed")
)

type Store struct {
	c  Config
	mu sync.Mutex
	// Exact keys prevent case-insensitive filesystems from accepting aliases.
	active  map[string]*share
	pending map[string]int64
	files   int
	used    int64
}

type metadata struct {
	Name    string    `json:"name"`
	Expires time.Time `json:"expires_at"`
	Once    bool      `json:"once"`
	Digest  []byte    `json:"revoke_sha256"`
}

type share struct {
	metadata
	size    int64
	readers int
	retired string // consumed directory, held until the last reader closes
}

type upload struct {
	s     *Store
	dir   string
	file  *os.File
	size  int64
	ready bool
}

func (s *Store) begin() (*upload, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.files >= s.c.MaxFiles {
		return nil, errFull
	}
	dir := filepath.Join(s.c.DataDir, "tmp", tempPrefix+capability(16))
	err := os.Mkdir(dir, 0700)
	if err != nil {
		return nil, err
	}
	s.files++
	return &upload{s: s, dir: dir}, nil
}

func (u *upload) write(r io.Reader) error {
	if u.dir == "" {
		return os.ErrClosed
	}
	f, err := os.OpenFile(filepath.Join(u.dir, "file"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	u.file = f
	_, err = io.Copy(u, r)
	closeErr := f.Close()
	u.file = nil
	if err != nil {
		return err
	}
	u.ready = closeErr == nil
	return closeErr
}

// Reserve before writing so concurrent streams cannot spend the same bytes.
func (u *upload) Write(p []byte) (int, error) {
	s := u.s
	n := int64(len(p))
	if n > s.c.MaxFileSize-u.size {
		return 0, errLarge
	}
	s.mu.Lock()
	if n > s.c.MaxStorage-s.used {
		s.mu.Unlock()
		return 0, errFull
	}
	s.used += n
	u.size += n
	s.mu.Unlock()
	return u.file.Write(p)
}

func (u *upload) abort() {
	if u.dir == "" {
		return
	}
	s := u.s
	s.mu.Lock()
	defer s.mu.Unlock()
	s.remove(u.dir, u.size)
	u.dir = ""
}

func capability(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func (u *upload) publish(name string, ttl time.Duration, once bool) (id, token string, expires time.Time, err error) {
	if !u.ready || u.dir == "" {
		return "", "", time.Time{}, errors.New("upload incomplete")
	}
	s := u.s
	id = capability(16)
	token = capability(32)
	digest := sha256.Sum256([]byte(token))
	expires = time.Now().UTC().Add(ttl)
	m := metadata{Name: name, Expires: expires, Once: once, Digest: digest[:]}
	data, err := json.Marshal(m)
	if err == nil {
		err = os.WriteFile(filepath.Join(u.dir, "meta.json"), data, 0600)
	}
	if err != nil {
		return "", "", time.Time{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err = os.Rename(u.dir, filepath.Join(s.c.DataDir, "active", id)); err != nil {
		return "", "", time.Time{}, err
	}
	u.dir = ""
	s.active[id] = &share{metadata: m, size: u.size}
	return id, token, expires, nil
}

type download struct {
	File    *os.File
	Name    string
	Size    int64
	Once    bool
	Expires time.Time
	s       *Store
	item    *share
}

func (s *Store) lookup(id string) *share {
	item := s.active[id]
	if item == nil || !time.Now().Before(item.Expires) {
		return nil
	}
	return item
}

func (s *Store) open(id string, head, hasRange bool) (*download, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	item := s.lookup(id)
	if item == nil {
		return nil, errMissing
	}
	if item.Once && hasRange && !head {
		return nil, errRange
	}
	f, err := os.Open(filepath.Join(s.c.DataDir, "active", id, "file"))
	if err != nil {
		return nil, err
	}
	item.readers++
	if item.Once && !head {
		if err = s.retire(id, item); err != nil {
			item.readers--
			f.Close()
			return nil, err
		}
	}
	return &download{File: f, Name: item.Name, Size: item.size, Once: item.Once, Expires: item.Expires, s: s, item: item}, nil
}

func (d *download) Close() error {
	s := d.s
	s.mu.Lock()
	defer s.mu.Unlock()
	if d.item == nil {
		return os.ErrClosed
	}
	err := d.File.Close()
	item := d.item
	d.item = nil
	item.readers--
	if item.readers == 0 && item.retired != "" {
		s.remove(item.retired, item.size)
	}
	return err
}

func (s *Store) revoke(id, token string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	item := s.lookup(id)
	if item == nil {
		return errMissing
	}
	digest := sha256.Sum256([]byte(token))
	if subtle.ConstantTimeCompare(digest[:], item.Digest) != 1 {
		return errUnauthorized
	}
	return s.retire(id, item)
}
