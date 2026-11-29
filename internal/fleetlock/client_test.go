package fleetlock

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPreRebootRequest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.Method != http.MethodPost || r.URL.Path != "/v1/pre-reboot" ||
			r.Header.Get("fleet-lock-protocol") != "true" || r.Header.Get("Content-Type") != "application/json" ||
			string(body) != `{"client_params":{"id":"abc","group":"db"}}` {
			t.Errorf("request %s %s %v %s", r.Method, r.URL.Path, r.Header, body)
		}
	}))
	defer srv.Close()
	c := &Client{URL: srv.URL, Group: "db", ID: "abc"}
	if err := c.PreReboot(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestSteadyStatePath(t *testing.T) {
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { path = r.URL.Path }))
	defer srv.Close()
	c := &Client{URL: srv.URL + "/", Group: "db", ID: "abc"}
	if err := c.SteadyState(context.Background()); err != nil || path != "/v1/steady-state" {
		t.Fatalf("path %q err %v", path, err)
	}
}

func TestNon200IsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		io.WriteString(w, `{"kind":"failed_lock","value":"x"}`)
	}))
	defer srv.Close()
	err := (&Client{URL: srv.URL, Group: "db", ID: "abc"}).PreReboot(context.Background())
	var fe *Error
	if !errors.As(err, &fe) || fe.Status != 500 || fe.Kind != "failed_lock" || fe.Value != "x" {
		t.Fatalf("err %#v", err)
	}
}

func TestUnparsableErrorBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(502)
		io.WriteString(w, "<html>bad gateway</html>")
	}))
	defer srv.Close()
	err := (&Client{URL: srv.URL, Group: "db", ID: "abc"}).PreReboot(context.Background())
	var fe *Error
	if !errors.As(err, &fe) || fe.Status != 502 || fe.Kind != "" {
		t.Fatalf("err %#v", err)
	}
}
