package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"
)

func testHTTP(t *testing.T) http.Handler {
	t.Helper()
	c := Config{BaseURL: "https://afs.example", Token: "private", DataDir: t.TempDir(), MaxFileSize: 100, MaxStorage: 500, MaxFiles: 10, DefaultTTL: time.Hour, MaxTTL: 24 * time.Hour}
	s, err := openStore(c)
	if err != nil {
		t.Fatal(err)
	}
	return newHandler(c, s)
}

func formRequest(t *testing.T, fields ...string) *http.Request {
	t.Helper()
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	for i := 0; i < len(fields); i += 2 {
		if fields[i] == "file" {
			p, err := w.CreateFormFile("file", `..\../应用 v1.apk`)
			if err != nil {
				t.Fatal(err)
			}
			io.WriteString(p, fields[i+1])
		} else {
			w.WriteField(fields[i], fields[i+1])
		}
	}
	w.Close()
	r := httptest.NewRequest("POST", "/", &b)
	r.Header.Set("Content-Type", w.FormDataContentType())
	r.Header.Set("Authorization", "Bearer private")
	return r
}

func perform(h http.Handler, r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func shareHTTP(t *testing.T, h http.Handler, once bool) (string, string) {
	t.Helper()
	w := perform(h, formRequest(t, "ttl", "1h", "file", "abcde", "once", fmt.Sprint(once)))
	var v map[string]string
	if json.Unmarshal(w.Body.Bytes(), &v) != nil || len(v) != 3 || !strings.HasPrefix(v["url"], "https://afs.example/") || len(v["revoke_token"]) != 43 {
		t.Fatal(w.Code, w.Body.String())
	}
	if _, err := time.Parse(time.RFC3339, v["expires_at"]); err != nil {
		t.Fatal(err)
	}
	return v["url"], v["revoke_token"]
}

func TestShareHTTP(t *testing.T) {
	h := testHTTP(t)
	url, key := shareHTTP(t, h, false)
	for _, method := range []string{"HEAD", "GET", "GET"} {
		w := perform(h, httptest.NewRequest(method, url, nil))
		b := "abcde"
		if method == "HEAD" {
			b = ""
		}
		disp, p, err := mime.ParseMediaType(w.Header().Get("Content-Disposition"))
		if err != nil || disp != "attachment" || p["filename"] != "应用 v1.apk" || w.Body.String() != b || w.Header().Get("Content-Length") != "5" || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("AFS-Once") != "false" || w.Header().Get("AFS-Expires-At") == "" {
			t.Fatal(w)
		}
	}
	r := httptest.NewRequest("GET", url, nil)
	r.Header.Set("Range", "bytes=1-2")
	if w := perform(h, r); w.Code != 206 || w.Body.String() != "bc" {
		t.Fatal(w)
	}
	for _, a := range []struct {
		key  string
		code int
	}{{"private", 401}, {key, 204}, {key, 404}} {
		r := httptest.NewRequest("DELETE", url, nil)
		r.Header.Set("Authorization", "Bearer "+a.key)
		if w := perform(h, r); w.Code != a.code {
			t.Fatal(w)
		}
	}
}

func TestOnceHTTP(t *testing.T) {
	h := testHTTP(t)
	url, _ := shareHTTP(t, h, true)
	for range 2 {
		if w := perform(h, httptest.NewRequest("HEAD", url, nil)); w.Code != 200 || w.Body.Len() != 0 {
			t.Fatal(w)
		}
	}
	r := httptest.NewRequest("GET", url, nil)
	r.Header.Set("Range", "bytes=1-")
	if w := perform(h, r); w.Code != 416 {
		t.Fatal(w)
	}
	results := make(chan *httptest.ResponseRecorder, 100)
	for range 100 {
		go func() { results <- perform(h, httptest.NewRequest("GET", url, nil)) }()
	}
	wins := 0
	for range 100 {
		w := <-results
		if w.Code == 200 && w.Body.String() == "abcde" {
			wins++
		} else if w.Code != 404 || strings.TrimSpace(w.Body.String()) != `{"error":"not_found"}` {
			t.Fatal(w)
		}
	}
	if wins != 1 {
		t.Fatal(wins)
	}
}

func TestInvalidHTTP(t *testing.T) {
	h := testHTTP(t)
	for _, f := range [][]string{{}, {"file", "a", "file", "b"}, {"ttl", "2d", "file", "a"}, {"once", "True", "file", ""}, {"file", "", "onec", "true"}, {"file", "", "once", "true", "once", "true"}} {
		if w := perform(h, formRequest(t, f...)); w.Code != 400 || !json.Valid(w.Body.Bytes()) {
			t.Fatal(f, w)
		}
	}
	for _, auth := range []string{"", "Bearer wrong", "Basic private"} {
		r := formRequest(t, "file", "a")
		r.Header.Set("Authorization", auth)
		if w := perform(h, r); w.Code != 401 {
			t.Fatal(w)
		}
	}
	if w := perform(h, formRequest(t, "file", strings.Repeat("a", 101))); w.Code != 413 {
		t.Fatal(w)
	}
	if w := perform(h, formRequest(t, "file", "")); w.Code != 201 {
		t.Fatal(w)
	}
	for _, path := range []string{"/../tmp", "/a/b", "/bad"} {
		if w := perform(h, httptest.NewRequest("HEAD", path, nil)); w.Code != 404 || w.Body.Len() != 0 {
			t.Fatal(w)
		}
	}
}

func TestAnonymousHelpAndLogs(t *testing.T) {
	var log bytes.Buffer
	old := slog.Default()
	defer slog.SetDefault(old)
	slog.SetDefault(slog.New(slog.NewJSONHandler(&log, nil)))
	c := Config{Anonymous: true, BaseURL: "https://trusted.example", DataDir: t.TempDir(), MaxFileSize: 100, MaxStorage: 500, MaxFiles: 1, DefaultTTL: time.Hour, MaxTTL: 24 * time.Hour}
	s, err := openStore(c)
	if err != nil {
		t.Fatal(err)
	}
	h := newHandler(c, s)
	w := perform(h, httptest.NewRequest("GET", "https://spoof.example/", nil))
	if !strings.Contains(w.Body.String(), c.BaseURL) || strings.Contains(w.Body.String(), "spoof") || strings.Contains(w.Body.String(), "$AFS_TOKEN") || !strings.Contains(w.Body.String(), "100 bytes/file") {
		t.Fatal(w)
	}
	r := formRequest(t, "file", "hidden-content")
	r.Header.Del("Authorization")
	w = perform(h, r)
	if w.Code != 201 {
		t.Fatal(w)
	}
	var v map[string]string
	json.Unmarshal(w.Body.Bytes(), &v)
	if w := perform(h, formRequest(t, "file", "")); w.Code != 507 {
		t.Fatal(w)
	}
	r = httptest.NewRequest("GET", v["url"], nil)
	r.Header.Set("Range", "bytes=20-")
	if w := perform(h, r); w.Code != 416 || !json.Valid(w.Body.Bytes()) {
		t.Fatal(w)
	}
	r = httptest.NewRequest("DELETE", v["url"], nil)
	r.Header.Set("Authorization", "Bearer "+v["revoke_token"])
	if w := perform(h, r); w.Code != 204 {
		t.Fatal(w)
	}
	if log.Len() == 0 {
		t.Fatal("no logs")
	}
	for _, secret := range []string{"private", "hidden-content", "应用", strings.TrimPrefix(v["url"], c.BaseURL+"/"), v["revoke_token"], "192.0.2.1"} {
		if strings.Contains(log.String(), secret) {
			t.Fatal("sensitive value logged")
		}
	}
}
func TestInterruptedUpload(t *testing.T) {
	h := testHTTP(t)
	for range 12 {
		r := formRequest(t, "file", "abc")
		r.Body = io.NopCloser(io.LimitReader(r.Body, r.ContentLength-12))
		if w := perform(h, r); w.Code != 400 {
			t.Fatal(w)
		}
	}
	shareHTTP(t, h, false)
}

func TestStreamingRoundTrip(t *testing.T) {
	const size = 16 << 20
	c := Config{Anonymous: true, DataDir: t.TempDir(), MaxFileSize: size, MaxStorage: size, MaxFiles: 1, DefaultTTL: time.Hour}
	s, err := openStore(c)
	if err != nil {
		t.Fatal(err)
	}
	h := newHandler(c, s)
	var framing bytes.Buffer
	m := multipart.NewWriter(&framing)
	if _, err = m.CreateFormFile("file", "large.bin"); err != nil {
		t.Fatal(err)
	}
	prefix := framing.String()
	framing.Reset()
	m.Close()
	payload := strings.Repeat("x", size)
	req := httptest.NewRequest("POST", "/", io.MultiReader(strings.NewReader(prefix), strings.NewReader(payload), &framing))
	req.Header.Set("Content-Type", m.FormDataContentType())
	// Keep the input and the response sink out of the allocation budget.
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	w := perform(h, req)
	var receipt map[string]string
	if w.Code != 201 || json.Unmarshal(w.Body.Bytes(), &receipt) != nil {
		t.Fatal(w)
	}
	sink := &countResponse{ResponseRecorder: httptest.NewRecorder()}
	h.ServeHTTP(sink, httptest.NewRequest("GET", receipt["url"], nil))
	runtime.ReadMemStats(&after)
	if sink.n != size {
		t.Fatalf("received %d bytes", sink.n)
	}
	if after.TotalAlloc-before.TotalAlloc > size/2 {
		t.Fatal("transfer allocated more than half the payload")
	}
}

type countResponse struct {
	*httptest.ResponseRecorder
	n int
}

func (w *countResponse) Write(p []byte) (int, error) { w.n += len(p); return len(p), nil }
