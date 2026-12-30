package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const tempPrefix = "afs-upload-"

func validShareID(id string) bool {
	if len(id) != 22 {
		return false
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(id)
	return err == nil && len(raw) == 16
}

func openStore(c Config) (*Store, error) {
	root, err := filepath.Abs(c.DataDir)
	if err != nil || c.DataDir == "" || root == filepath.Dir(root) {
		return nil, errors.New("invalid data directory")
	}
	for _, state := range []string{"", "active", "tmp", "consumed"} {
		dir := filepath.Join(root, state)
		if err := os.MkdirAll(dir, 0700); err != nil {
			return nil, err
		}
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() {
			return nil, errors.New("unsafe storage directory")
		}
	}
	c.DataDir = root
	s := &Store{c: c, active: make(map[string]*share), pending: make(map[string]int64)}
	for _, state := range []string{"active", "tmp", "consumed"} {
		dir := filepath.Join(root, state)
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			id := entry.Name()
			path := filepath.Join(dir, id)
			if state == "tmp" && !strings.HasPrefix(id, tempPrefix) {
				continue
			}
			if state == "tmp" {
				id = strings.TrimPrefix(id, tempPrefix)
			}
			if !entry.IsDir() || !validShareID(id) {
				if state == "active" {
					return nil, errors.New("invalid share directory")
				}
				continue
			}
			if state != "active" {
				if err := removeShareDir(path); err != nil {
					return nil, err
				}
				continue
			}
			data, err := os.ReadFile(filepath.Join(path, "meta.json"))
			if err != nil {
				return nil, err
			}
			var m metadata
			if json.Unmarshal(data, &m) != nil || len(m.Digest) != 32 || m.Expires.IsZero() {
				return nil, errors.New("invalid share metadata")
			}
			info, err := os.Lstat(filepath.Join(path, "file"))
			if err != nil {
				return nil, err
			}
			if !info.Mode().IsRegular() {
				return nil, errors.New("invalid share file")
			}
			s.active[id] = &share{metadata: m, size: info.Size()}
			s.files++
			s.used += info.Size()
		}
	}
	s.cleanup()
	return s, nil
}

// Move out of active before deletion. A crash during removal cannot revive a share.
func (s *Store) retire(id string, item *share) error {
	dir := filepath.Join(s.c.DataDir, "consumed", id)
	if err := os.Rename(filepath.Join(s.c.DataDir, "active", id), dir); err != nil {
		return err
	}
	delete(s.active, id)
	item.retired = dir
	if item.readers == 0 {
		s.remove(dir, item.size)
	}
	return nil
}

// Never recursively delete a directory found under a configured path.
func removeShareDir(dir string) (err error) {
	defer func() {
		if err != nil {
			slog.Error("storage cleanup failed")
		}
	}()
	info, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("unsafe cleanup directory")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.Type().IsRegular() || (entry.Name() != "file" && entry.Name() != "meta.json") {
			return errors.New("unexpected storage entry")
		}
	}
	for _, entry := range entries {
		if err := os.Remove(filepath.Join(dir, entry.Name())); err != nil {
			return err
		}
	}
	return os.Remove(dir)
}

func (s *Store) remove(dir string, size int64) {
	if removeShareDir(dir) != nil {
		s.pending[dir] = size
		return
	}
	delete(s.pending, dir)
	s.files--
	s.used -= size
}

func (s *Store) cleanup() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for dir, size := range s.pending {
		s.remove(dir, size)
	}
	now := time.Now()
	for id, item := range s.active {
		if !now.Before(item.Expires) {
			if err := s.retire(id, item); err != nil {
				slog.Error("expired share cleanup failed")
			}
		}
	}
}
