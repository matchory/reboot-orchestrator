package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

var now = time.Date(2026, 12, 1, 1, 30, 0, 0, time.UTC)

// fakeAM is an Alertmanager v2 API holding one silence.
type fakeAM struct {
	mu      sync.Mutex
	posts   []silence
	deleted []string
	state   string // of the silence GET returns; "" answers 404
	fail    int    // answer every request with this status
	got     []string
	delFail int // answer DELETE with this status (Alertmanager 0.25 answers 500 for a silence it no longer has)
}

func (f *fakeAM) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != 0 {
		w.WriteHeader(f.fail)
		return
	}
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/am/api/v2/silences":
		var s silence
		if err := json.NewDecoder(r.Body).Decode(&s); err != nil {
			w.WriteHeader(400)
			return
		}
		f.posts = append(f.posts, s)
		json.NewEncoder(w).Encode(map[string]string{"silenceID": "new-id"})
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/am/api/v2/silence/"):
		id := strings.TrimPrefix(r.URL.Path, "/am/api/v2/silence/")
		f.got = append(f.got, id)
		if f.state == "" {
			http.NotFound(w, r)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{
			"id": id, "status": map[string]string{"state": f.state},
			"matchers": []Matcher{{"instance", "web-1", false, true}},
			"startsAt": now.Add(-time.Hour), "endsAt": now.Add(time.Hour),
			"createdBy": "reboot-orchestrator", "comment": "reboot of web-1",
		})
	case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/am/api/v2/silence/"):
		f.deleted = append(f.deleted, strings.TrimPrefix(r.URL.Path, "/am/api/v2/silence/"))
		if f.delFail != 0 {
			w.WriteHeader(f.delFail)
			return
		}
		if f.state == "" {
			http.NotFound(w, r)
		}
	default:
		w.WriteHeader(500)
	}
}

func testSettings(t *testing.T, srv *httptest.Server, f *fakeAM) settings {
	t.Helper()
	u, _ := url.Parse(srv.URL + "/am")
	return settings{
		URL:      u,
		Matchers: []Matcher{{"instance", "web-1", false, true}},
		Host:     "web-1",
		Duration: 2 * time.Hour,
		Grace:    15 * time.Minute,
		HTTP:     srv.Client(),
	}
}

func newAM(t *testing.T) (*fakeAM, *httptest.Server) {
	f := &fakeAM{state: "active"}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, srv
}

func writeID(t *testing.T, dir, id string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, idFile), []byte(id+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readID(dir string) string {
	b, _ := os.ReadFile(filepath.Join(dir, idFile))
	return strings.TrimSpace(string(b))
}

func want(t *testing.T, code int, reason string, wantCode int) {
	t.Helper()
	if code != wantCode {
		t.Fatalf("got %d %q, want %d", code, reason, wantCode)
	}
}

func TestDrainCreatesSilence(t *testing.T) {
	f, srv := newAM(t)
	dir := t.TempDir()
	code, reason := drain(t.Context(), testSettings(t, srv, f), dir, now)
	want(t, code, reason, 0)
	if len(f.posts) != 1 {
		t.Fatalf("posts %+v", f.posts)
	}
	p := f.posts[0]
	if p.ID != "" || !p.StartsAt.Equal(now.Add(-startSkew)) || !p.EndsAt.Equal(now.Add(2*time.Hour)) ||
		len(p.Matchers) != 1 || p.Matchers[0].Value != "web-1" || p.CreatedBy != "reboot-orchestrator" || p.Comment != "reboot of web-1" {
		t.Fatalf("silence %+v", p)
	}
	if readID(dir) != "new-id" {
		t.Fatalf("id %q", readID(dir))
	}
}

func TestRestoreAbortedExpires(t *testing.T) {
	f, srv := newAM(t)
	dir := t.TempDir()
	writeID(t, dir, "old-id")
	code, reason := restore(t.Context(), testSettings(t, srv, f), dir, "aborted", now)
	want(t, code, reason, 0)
	if len(f.deleted) != 1 || len(f.posts) != 0 || readID(dir) != "" {
		t.Fatalf("deleted %v posts %v id %q", f.deleted, f.posts, readID(dir))
	}
}

func TestRestoreAfterBootShortens(t *testing.T) {
	f, srv := newAM(t)
	dir := t.TempDir()
	writeID(t, dir, "old-id")
	code, reason := restore(t.Context(), testSettings(t, srv, f), dir, "after-boot", now)
	want(t, code, reason, 0)
	if len(f.posts) != 1 || f.posts[0].ID != "old-id" || !f.posts[0].EndsAt.Equal(now.Add(15*time.Minute)) ||
		len(f.posts[0].Matchers) != 1 || len(f.deleted) != 0 || readID(dir) != "" {
		t.Fatalf("posts %+v deleted %v id %q", f.posts, f.deleted, readID(dir))
	}
}

func TestRestoreAfterBootKeepsEarlierEnd(t *testing.T) {
	f, srv := newAM(t)
	dir := t.TempDir()
	writeID(t, dir, "old-id")
	s := testSettings(t, srv, f)
	s.Grace = 3 * time.Hour
	code, reason := restore(t.Context(), s, dir, "after-boot", now)
	want(t, code, reason, 0)
	if len(f.posts) != 0 {
		t.Fatalf("extended the silence: %+v", f.posts)
	}
}

func TestRestoreSilenceGoneOrExpiredPasses(t *testing.T) {
	for _, state := range []string{"", "expired"} {
		f, srv := newAM(t)
		f.state = state
		dir := t.TempDir()
		writeID(t, dir, "old-id")
		for _, ctx := range []string{"aborted", "after-boot"} {
			writeID(t, dir, "old-id")
			code, reason := restore(t.Context(), testSettings(t, srv, f), dir, ctx, now)
			want(t, code, reason, 0)
			if len(f.posts) != 0 || readID(dir) != "" {
				t.Fatalf("state %q %s: posts %+v id %q", state, ctx, f.posts, readID(dir))
			}
		}
	}
}

func TestRestoreWithoutIDPasses(t *testing.T) {
	f, srv := newAM(t)
	code, reason := restore(t.Context(), testSettings(t, srv, f), t.TempDir(), "after-boot", now)
	want(t, code, reason, 0)
}

func TestUnreachableFails(t *testing.T) {
	f, srv := newAM(t)
	s := testSettings(t, srv, f)
	srv.Close()
	dir := t.TempDir()
	code, _ := drain(t.Context(), s, dir, now)
	want(t, code, "", 1)
	writeID(t, dir, "old-id")
	code, _ = restore(t.Context(), s, dir, "after-boot", now)
	want(t, code, "", 1)
	if readID(dir) != "old-id" {
		t.Fatal("id dropped after a failed restore")
	}
}

func TestNon2xxFails(t *testing.T) {
	f, srv := newAM(t)
	f.fail = 503
	code, reason := drain(t.Context(), testSettings(t, srv, f), t.TempDir(), now)
	want(t, code, reason, 1)
	if !strings.Contains(reason, "HTTP 503") {
		t.Fatalf("reason %q", reason)
	}
}

func TestCredentialsAsBasicAuth(t *testing.T) {
	var user, pass string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, _ = r.BasicAuth()
		json.NewEncoder(w).Encode(map[string]string{"silenceID": "x"})
	}))
	defer srv.Close()
	s := testSettings(t, srv, nil)
	s.URL, _ = url.Parse(strings.Replace(srv.URL, "http://", "http://am:s3cret@", 1))
	code, reason := drain(t.Context(), s, t.TempDir(), now)
	want(t, code, reason, 0)
	if user != "am" || pass != "s3cret" {
		t.Fatalf("auth %q %q", user, pass)
	}
}

func TestReasonRedactsCredentials(t *testing.T) {
	u, _ := url.Parse("http://am:s3cret@127.0.0.1:1/")
	s := settings{URL: u, Matchers: []Matcher{{"a", "b", false, true}}, Host: "h", Duration: time.Hour, Grace: time.Minute, HTTP: http.DefaultClient}
	code, reason := drain(t.Context(), s, t.TempDir(), now)
	if code != 1 || strings.Contains(reason, "s3cret") || !strings.HasPrefix(reason, "alertmanager: ") {
		t.Fatalf("got %d %q", code, reason)
	}
}

func TestRestoreAbortedDeleteErrorOnGoneSilencePasses(t *testing.T) {
	for _, state := range []string{"", "expired"} {
		f, srv := newAM(t)
		f.state, f.delFail = state, 500
		dir := t.TempDir()
		writeID(t, dir, "old-id")
		code, reason := restore(t.Context(), testSettings(t, srv, f), dir, "aborted", now)
		want(t, code, reason, 0)
		if readID(dir) != "" {
			t.Fatalf("state %q: id kept", state)
		}
	}
}

func TestRestoreAbortedDeleteErrorOnActiveSilenceFails(t *testing.T) {
	f, srv := newAM(t)
	f.delFail = 500
	dir := t.TempDir()
	writeID(t, dir, "old-id")
	code, reason := restore(t.Context(), testSettings(t, srv, f), dir, "aborted", now)
	want(t, code, reason, 1)
	if readID(dir) != "old-id" {
		t.Fatal("id dropped while the silence is still active")
	}
}

func TestDrainUnrecordedSilenceIsRemoved(t *testing.T) {
	f, srv := newAM(t)
	missing := filepath.Join(t.TempDir(), "gone")
	code, reason := drain(t.Context(), testSettings(t, srv, f), missing, now)
	want(t, code, reason, 1)
	if len(f.deleted) != 1 || f.deleted[0] != "new-id" {
		t.Fatalf("deleted %v", f.deleted)
	}
}

func TestSilenceIDEscapedOnce(t *testing.T) {
	f, srv := newAM(t)
	dir := t.TempDir()
	writeID(t, dir, "a b%")
	code, reason := restore(t.Context(), testSettings(t, srv, f), dir, "aborted", now)
	want(t, code, reason, 0)
	if len(f.got) != 1 || f.got[0] != "a b%" || len(f.deleted) != 1 || f.deleted[0] != "a b%" {
		t.Fatalf("got %q deleted %q", f.got, f.deleted)
	}
}

func TestDrainUnrecordedSilenceFailedDeleteIsReported(t *testing.T) {
	f, srv := newAM(t)
	f.delFail = 500
	missing := filepath.Join(t.TempDir(), "gone")
	code, reason := drain(t.Context(), testSettings(t, srv, f), missing, now)
	want(t, code, reason, 1)
	if !strings.Contains(reason, "expiring it: HTTP 500") || !strings.Contains(reason, "new-id stays active") {
		t.Fatalf("reason %q", reason)
	}
}
