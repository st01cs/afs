package main

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type handler struct {
	c     Config
	store *Store
}

func newHandler(c Config, s *Store) http.Handler { return &handler{c, s} }

func respond(w http.ResponseWriter, status int, data map[string]string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if data != nil {
		json.NewEncoder(w).Encode(data)
	}
}

func fail(w http.ResponseWriter, r *http.Request, status int, code string) {
	if status == 401 {
		w.Header().Set("WWW-Authenticate", "Bearer")
	}
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == "HEAD" {
		respond(w, status, nil)
		return
	}
	respond(w, status, map[string]string{"error": code})
}

func storeFailure(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, errMissing):
		fail(w, r, 404, "not_found")
	case errors.Is(err, errUnauthorized):
		fail(w, r, 401, "unauthorized")
	case errors.Is(err, errLarge):
		fail(w, r, 413, "file_too_large")
	case errors.Is(err, errFull):
		fail(w, r, 507, "storage_full")
	case errors.Is(err, errRange):
		fail(w, r, 416, "range_not_satisfiable")
	case errors.Is(err, io.ErrUnexpectedEOF):
		fail(w, r, 400, "invalid_form")
	default:
		slog.Error("storage operation failed")
		fail(w, r, 500, "internal_error")
	}
}

func bearer(r *http.Request) string {
	scheme, key, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || len(r.Header.Values("Authorization")) != 1 {
		return ""
	}
	return key
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.URL.Path == "/" {
		switch r.Method {
		case "GET":
			h.help(w)
		case "POST":
			h.upload(w, r)
		default:
			w.Header().Set("Allow", "GET, POST")
			fail(w, r, 405, "method_not_allowed")
		}
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/")
	if !validShareID(id) {
		fail(w, r, 404, "not_found")
		return
	}
	switch r.Method {
	case "GET", "HEAD":
		h.download(w, r, id)
	case "DELETE":
		if err := h.store.revoke(id, bearer(r)); err != nil {
			storeFailure(w, r, err)
			return
		}
		w.WriteHeader(204)
		slog.Info("revoke")
	default:
		w.Header().Set("Allow", "GET, HEAD, DELETE")
		fail(w, r, 405, "method_not_allowed")
	}
}

func (h *handler) help(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	auth := ` -H "Authorization: Bearer $AFS_TOKEN"`
	if h.c.Anonymous {
		auth = ""
	}
	fmt.Fprintf(w, `AFS - Agent File Sharing
Upload: curl -fsS%s -F file=@FILE %s/
Optional: -F ttl=1h (positive integer + s/m/h/d, default %ds, max %ds)
          -F once=true (first accepted GET consumes it, even a link preview)
Limits: %d bytes/file, %d bytes total, %d files
Share url and expires_at only. Keep revoke_token private.
Inspect: curl -fsSI "$URL"
Download: curl -fsS "$URL" -o FILE
Revoke: curl -fsS -X DELETE -H "Authorization: Bearer $REVOKE_TOKEN" "$URL"
`, auth, h.c.BaseURL, h.c.DefaultTTL/time.Second, h.c.MaxTTL/time.Second, h.c.MaxFileSize, h.c.MaxStorage, h.c.MaxFiles)
}

func safeName(s string) string {
	s = strings.TrimSpace(path.Base(strings.ReplaceAll(s, `\`, "/")))
	if s == "." || s == ".." || s == "/" || s == "" || len(s) > 255 || !utf8.ValidString(s) || strings.ContainsFunc(s, unicode.IsControl) {
		return "download"
	}
	return s
}

func (h *handler) upload(w http.ResponseWriter, r *http.Request) {
	if !h.c.Anonymous && (h.c.Token == "" || subtle.ConstantTimeCompare([]byte(bearer(r)), []byte(h.c.Token)) != 1) {
		fail(w, r, 401, "unauthorized")
		return
	}
	if typ, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); typ != "multipart/form-data" {
		fail(w, r, 400, "invalid_form")
		return
	}
	mr, err := r.MultipartReader()
	if err != nil {
		fail(w, r, 400, "invalid_form")
		return
	}
	u, err := h.store.begin()
	if err != nil {
		storeFailure(w, r, err)
		return
	}
	defer u.abort()
	ttl, once := h.c.DefaultTTL, false
	var name string
	seen := map[string]bool{}
	for {
		p, err := mr.NextRawPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			fail(w, r, 400, "invalid_form")
			return
		}
		key := p.FormName()
		if seen[key] || len(p.Header.Values("Content-Disposition")) != 1 {
			fail(w, r, 400, "invalid_form")
			return
		}
		seen[key] = true
		switch key {
		case "file":
			name = safeName(p.FileName())
			if err := u.write(p); err != nil {
				storeFailure(w, r, err)
				return
			}
		case "ttl", "once":
			b, err := io.ReadAll(io.LimitReader(p, 65))
			if err != nil || len(b) > 64 || p.FileName() != "" {
				fail(w, r, 400, "invalid_form")
				return
			}
			if key == "ttl" {
				ttl, err = parseTTL(string(b))
				if err != nil || ttl > h.c.MaxTTL {
					fail(w, r, 400, "invalid_ttl")
					return
				}
			} else {
				if string(b) != "true" && string(b) != "false" {
					fail(w, r, 400, "invalid_once")
					return
				}
				once = string(b) == "true"
			}
		default:
			fail(w, r, 400, "invalid_form")
			return
		}
	}
	if !seen["file"] {
		fail(w, r, 400, "missing_file")
		return
	}
	id, token, expires, err := u.publish(name, ttl, once)
	if err != nil {
		storeFailure(w, r, err)
		return
	}
	slog.Info("upload", "once", once)
	respond(w, 201, map[string]string{"url": h.c.BaseURL + "/" + id, "revoke_token": token, "expires_at": expires.UTC().Format(time.RFC3339Nano)})
}

func (h *handler) download(w http.ResponseWriter, r *http.Request, id string) {
	head := r.Method == "HEAD"
	hasRange := !head && len(r.Header.Values("Range")) > 0
	d, err := h.store.open(id, head, hasRange)
	if err != nil {
		storeFailure(w, r, err)
		return
	}
	defer d.Close()
	hdr := w.Header()
	hdr.Set("Content-Type", "application/octet-stream")
	hdr.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": d.Name}))
	hdr.Set("AFS-Once", strconv.FormatBool(d.Once))
	hdr.Set("AFS-Expires-At", d.Expires.UTC().Format(time.RFC3339Nano))
	if !d.Once {
		hdr.Set("Accept-Ranges", "bytes")
	}
	if hasRange {
		http.ServeContent(&rangeResponse{ResponseWriter: w, req: r}, r, "", time.Time{}, d.File)
		return
	}
	hdr.Set("Content-Length", strconv.FormatInt(d.Size, 10))
	if head {
		w.WriteHeader(200)
		return
	}
	slog.Info("download", "size", d.Size, "once", d.Once)
	if _, err := io.Copy(w, d.File); err != nil {
		slog.Warn("download interrupted")
	}
}

// ServeContent handles byte ranges but emits plain text for errors.
type rangeResponse struct {
	http.ResponseWriter
	req    *http.Request
	failed bool
}

func (w *rangeResponse) WriteHeader(code int) {
	if code < 400 {
		w.ResponseWriter.WriteHeader(code)
		return
	}
	w.failed = true
	w.Header().Del("Content-Disposition")
	w.Header().Del("Content-Length")
	reason := "internal_error"
	switch code {
	case 416:
		reason = "range_not_satisfiable"
	case 412:
		reason = "precondition_failed"
	}
	fail(w.ResponseWriter, w.req, code, reason)
}

func (w *rangeResponse) Write(p []byte) (int, error) {
	if w.failed {
		return len(p), nil
	}
	return w.ResponseWriter.Write(p)
}
