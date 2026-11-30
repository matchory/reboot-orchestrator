package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestParseURL(t *testing.T) {
	for _, c := range []struct{ raw, err string }{
		{"https://u:p@am:9093/prefix", ""},
		{"", "X_URL: required"},
		{"am:9093", "X_URL: want an http or https URL"},
		{"http://", "X_URL: want an http or https URL with a host, got http://"},
		{"http://a\x7f", "X_URL: not a valid URL"},
	} {
		_, err := ParseURL("X_URL", c.raw)
		got := ""
		if err != nil {
			got = err.Error()
		}
		if got != c.err {
			t.Errorf("%q: got %q, want %q", c.raw, got, c.err)
		}
	}
}

func TestEndpointDropsCredentialsAndQuery(t *testing.T) {
	u, _ := url.Parse("https://u:secret@am:9093/p?token=x")
	if got := Endpoint(u); got != "https://am:9093/p" {
		t.Fatalf("got %q", got)
	}
}

func TestDoJSONWithBasicAuthAndPrefix(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		if !ok || u != "u" || p != "s3cret" || r.URL.Path != "/prefix/api/x" || r.URL.Query().Get("q") != "1" || r.Method != http.MethodPost {
			t.Errorf("request %s %s auth %v %q %q", r.Method, r.URL, ok, u, p)
		}
		var in map[string]string
		json.NewDecoder(r.Body).Decode(&in)
		if in["a"] != "b" || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("body %v", in)
		}
		w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	base, _ := url.Parse(strings.Replace(srv.URL, "http://", "http://u:s3cret@", 1) + "/prefix/")
	var out struct{ OK bool }
	status, err := Client{Base: base, HTTP: srv.Client()}.Do(t.Context(), http.MethodPost, "/api/x", url.Values{"q": {"1"}}, map[string]string{"a": "b"}, &out)
	if err != nil || status != 200 || !out.OK {
		t.Fatalf("status %d err %v out %+v", status, err, out)
	}
}

func TestDoNon2xxIsNoError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) }))
	defer srv.Close()
	base, _ := url.Parse(srv.URL)
	var out struct{}
	status, err := Client{Base: base, HTTP: srv.Client()}.Do(t.Context(), http.MethodGet, "/x", nil, nil, &out)
	if err != nil || status != 404 {
		t.Fatalf("status %d err %v", status, err)
	}
}

func TestDoErrorRedactsCredentials(t *testing.T) {
	base, _ := url.Parse("http://u:s3cret@127.0.0.1:1/")
	_, err := Client{Base: base, HTTP: http.DefaultClient}.Do(t.Context(), http.MethodGet, "/x", nil, nil, nil)
	if err == nil || strings.Contains(err.Error(), "s3cret") || !strings.HasPrefix(err.Error(), "http://127.0.0.1:1/x: ") {
		t.Fatalf("err %v", err)
	}
}

func TestDoUnreadableAnswer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("<html>")) }))
	defer srv.Close()
	base, _ := url.Parse(srv.URL)
	var out struct{}
	if _, err := (Client{Base: base, HTTP: srv.Client()}).Do(t.Context(), http.MethodGet, "/x", nil, nil, &out); err == nil || !strings.Contains(err.Error(), "unreadable answer") {
		t.Fatalf("err %v", err)
	}
}

func TestParseURLRawUserinfo(t *testing.T) {
	u, err := ParseURL("X_URL", `https://user:p"a\s@s:w@es:9200/p`)
	if err != nil {
		t.Fatal(err)
	}
	pw, _ := u.User.Password()
	if u.User.Username() != "user" || pw != `p"a\s@s:w` || u.Host != "es:9200" || u.Path != "/p" {
		t.Fatalf("got %q %q %q %q", u.User.Username(), pw, u.Host, u.Path)
	}
}

func TestParseURLRawUserinfoErrorHidesIt(t *testing.T) {
	_, err := ParseURL("X_URL", "http://u:secret\"@bad host/")
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("err %v", err)
	}
}

func TestParseURLEscapedSlashInPassword(t *testing.T) {
	u, err := ParseURL("X_URL", "https://u:12%2Fb@es:9200")
	if err != nil {
		t.Fatal(err)
	}
	if pw, _ := u.User.Password(); pw != "12/b" || u.Host != "es:9200" {
		t.Fatalf("got %q %q", pw, u.Host)
	}
}
