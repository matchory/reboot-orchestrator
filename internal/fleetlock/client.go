// Package fleetlock is a client of the FleetLock protocol.
package fleetlock

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const requestTimeout = 60 * time.Second

type Client struct {
	URL, Group, ID string
	HTTP           *http.Client // nil: a default client; redirects are never followed
}

// Error is a non-200 answer. Kind and Value come from the JSON error body;
// Kind is empty if the body did not parse.
type Error struct {
	Status      int
	Kind, Value string
}

func (e *Error) Error() string {
	switch {
	case e.Kind == "":
		return fmt.Sprintf("HTTP %d", e.Status)
	case e.Value == "":
		return fmt.Sprintf("HTTP %d: %s", e.Status, e.Kind)
	}
	return fmt.Sprintf("HTTP %d: %s: %s", e.Status, e.Kind, e.Value)
}

func (c *Client) PreReboot(ctx context.Context) error { return c.post(ctx, "/v1/pre-reboot") }

func (c *Client) SteadyState(ctx context.Context) error { return c.post(ctx, "/v1/steady-state") }

func (c *Client) post(ctx context.Context, endpoint string) error {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	var body struct {
		ClientParams struct {
			ID    string `json:"id"`
			Group string `json:"group"`
		} `json:"client_params"`
	}
	body.ClientParams.ID, body.ClientParams.Group = c.ID, c.Group
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSuffix(c.URL, "/")+endpoint, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("fleet-lock-protocol", "true")
	req.Header.Set("Content-Type", "application/json")
	var hc http.Client
	if c.HTTP != nil {
		hc = *c.HTTP
	}
	// A redirect answered with 200 elsewhere is not this server granting the lock.
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		return nil
	}
	e := &Error{Status: resp.StatusCode}
	var eb struct{ Kind, Value string }
	if json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&eb) == nil {
		e.Kind, e.Value = eb.Kind, eb.Value
	}
	return e
}
