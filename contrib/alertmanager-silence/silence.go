package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/matchory/reboot-orchestrator/contrib/internal/hookexit"
	"github.com/matchory/reboot-orchestrator/contrib/internal/httpapi"
)

// idFile, in $STATE_DIRECTORY, holds the ID of the silence the drain made.
const idFile = "silence-id"

type settings struct {
	URL             *url.URL
	Matchers        []Matcher
	Host            string
	Duration, Grace time.Duration
	HTTP            *http.Client
}

type silence struct {
	ID        string    `json:"id,omitempty"`
	Matchers  []Matcher `json:"matchers"`
	StartsAt  time.Time `json:"startsAt"`
	EndsAt    time.Time `json:"endsAt"`
	CreatedBy string    `json:"createdBy"`
	Comment   string    `json:"comment"`
	Status    *struct {
		State string `json:"state"`
	} `json:"status,omitempty"`
}

func (s settings) api() httpapi.Client { return httpapi.Client{Base: s.URL, HTTP: s.HTTP} }

func fail(err error) (int, string) { return hookexit.Fail, "alertmanager: " + err.Error() }

func failStatus(s settings, status int) (int, string) {
	return hookexit.Fail, fmt.Sprintf("alertmanager: %s: HTTP %d", httpapi.Endpoint(s.URL), status)
}

// startSkew backdates the silence's start, so a host clock ahead of
// Alertmanager's does not leave it pending; Alertmanager moves a start in
// the past to its own now.
const startSkew = 10 * time.Minute

// drain silences the host's alerts for Duration, so a host that never comes
// back is not silenced for good.
func drain(ctx context.Context, s settings, stateDir string, now time.Time) (int, string) {
	sil := silence{
		Matchers:  s.Matchers,
		StartsAt:  now.Add(-startSkew),
		EndsAt:    now.Add(s.Duration),
		CreatedBy: "reboot-orchestrator",
		Comment:   "reboot of " + s.Host,
	}
	id, code, reason := post(ctx, s, sil)
	if code != hookexit.Pass {
		return code, reason
	}
	if err := os.WriteFile(filepath.Join(stateDir, idFile), []byte(id+"\n"), 0o644); err != nil {
		// Without its ID no restore could end the silence: end it now.
		status, derr := s.api().Do(ctx, http.MethodDelete, "/api/v2/silence/"+id, nil, nil, nil)
		if derr == nil && status/100 != 2 {
			derr = fmt.Errorf("HTTP %d", status)
		}
		if derr != nil {
			return hookexit.Fail, "recording the silence: " + err.Error() + "; expiring it: " + derr.Error() + "; silence " + id + " stays active"
		}
		return hookexit.Fail, "recording the silence: " + err.Error()
	}
	return hookexit.Pass, ""
}

// restore ends the silence. After an aborted attempt the host did not
// reboot, so it expires at once (units the stop batch stopped may still be
// starting, and may alert); after a reboot the services are still starting, so it
// ends Grace from now instead. A silence that is gone or over needs nothing.
func restore(ctx context.Context, s settings, stateDir, restoreCtx string, now time.Time) (int, string) {
	path := filepath.Join(stateDir, idFile)
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return hookexit.Pass, ""
	}
	if err != nil {
		return hookexit.Fail, "reading the silence ID: " + err.Error()
	}
	id := strings.TrimSpace(string(b))
	done := func() (int, string) {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return hookexit.Fail, "removing the silence ID: " + err.Error()
		}
		return hookexit.Pass, ""
	}

	cur, gone, code, reason := get(ctx, s, id)
	if code != hookexit.Pass {
		return code, reason
	}
	if gone {
		return done()
	}
	if restoreCtx == "aborted" {
		// Asked first: Alertmanager 0.25 answers a DELETE of a silence it
		// has dropped with 500, which would fail this restore for good.
		status, err := s.api().Do(ctx, http.MethodDelete, "/api/v2/silence/"+id, nil, nil, nil)
		if err != nil {
			return fail(err)
		}
		if status/100 != 2 && status != http.StatusNotFound {
			return failStatus(s, status)
		}
		return done()
	}

	end := now.Add(s.Grace)
	if !cur.EndsAt.After(end) {
		return done()
	}
	cur.ID, cur.EndsAt, cur.Status = id, end, nil
	if _, code, reason := post(ctx, s, cur); code != hookexit.Pass {
		return code, reason
	}
	return done()
}

// get reads silence id; gone is true when Alertmanager no longer has it or
// it has expired.
func get(ctx context.Context, s settings, id string) (cur silence, gone bool, code int, reason string) {
	status, err := s.api().Do(ctx, http.MethodGet, "/api/v2/silence/"+id, nil, nil, &cur)
	if err != nil {
		code, reason = fail(err)
		return cur, false, code, reason
	}
	if status == http.StatusNotFound {
		return cur, true, hookexit.Pass, ""
	}
	if status/100 != 2 {
		code, reason = failStatus(s, status)
		return cur, false, code, reason
	}
	return cur, cur.Status != nil && cur.Status.State == "expired", hookexit.Pass, ""
}

func post(ctx context.Context, s settings, sil silence) (string, int, string) {
	var out struct {
		SilenceID string `json:"silenceID"`
	}
	status, err := s.api().Do(ctx, http.MethodPost, "/api/v2/silences", nil, sil, &out)
	if err != nil {
		code, reason := fail(err)
		return "", code, reason
	}
	if status/100 != 2 {
		code, reason := failStatus(s, status)
		return "", code, reason
	}
	if out.SilenceID == "" {
		return "", hookexit.Fail, "alertmanager: answer without a silence ID"
	}
	return out.SilenceID, hookexit.Pass, ""
}
