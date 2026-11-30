// Package httpapi is what the contrib helpers that talk to an HTTP API share:
// checking the configured URL, and requests whose errors never carry the
// credentials the URL may hold.
package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// maxBody caps an answer; a truncated body fails to decode.
const maxBody = 8 << 20

// ParseURL checks the value of the variable name is an http(s) URL with a
// host. Its errors never quote the value, which may hold a password.
func ParseURL(name, raw string) (*url.URL, error) {
	if raw == "" {
		return nil, errors.New(name + ": required")
	}
	u, err := url.Parse(raw)
	if err != nil {
		if u, err = parseRawUserinfo(raw); err != nil {
			return nil, errors.New(name + ": not a valid URL")
		}
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		// Without an http(s) scheme the "scheme" may be a username.
		return nil, errors.New(name + ": want an http or https URL")
	}
	if u.Host == "" {
		return nil, fmt.Errorf("%s: want an http or https URL with a host, got %s", name, Endpoint(u))
	}
	return u, nil
}

// parseRawUserinfo reads a URL whose password holds characters url.Parse
// refuses unescaped, such as a quote or a backslash. The user info ends at
// the last @ before the host.
func parseRawUserinfo(raw string) (*url.URL, error) {
	scheme, rest, ok := strings.Cut(raw, "://")
	at := strings.LastIndex(rest, "@")
	if !ok || at < 0 {
		return nil, errors.New("no user info")
	}
	u, err := url.Parse(scheme + "://" + rest[at+1:])
	if err != nil {
		return nil, err
	}
	user, pw, hasPW := strings.Cut(rest[:at], ":")
	if hasPW {
		u.User = url.UserPassword(user, pw)
	} else {
		u.User = url.User(user)
	}
	return u, nil
}

// Endpoint names a server for reasons and logs: no user info, no query.
func Endpoint(u *url.URL) string {
	return u.Scheme + "://" + u.Host + u.Path
}

// Client sends requests below Base, with Base's user info as basic auth.
type Client struct {
	Base *url.URL
	HTTP *http.Client
}

// Do sends in, if not nil, as JSON to path below Base and decodes a 2xx
// answer into out, if not nil. A non-2xx answer is no error: the caller
// reads the status. Errors name the endpoint, never the credentials.
func (c Client) Do(ctx context.Context, method, path string, query url.Values, in, out any) (int, error) {
	target := *c.Base
	target.User = nil
	target.Path = strings.TrimRight(target.Path, "/") + path
	target.RawPath = ""
	target.RawQuery = query.Encode()
	where := Endpoint(&target)

	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return 0, fmt.Errorf("%s: %w", where, err)
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, target.String(), body)
	if err != nil {
		return 0, fmt.Errorf("%s: cannot build request", where)
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.Base.User != nil {
		pw, _ := c.Base.User.Password()
		req.SetBasicAuth(c.Base.User.Username(), pw)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		// url.Error quotes the URL; its inner error does not.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return 0, fmt.Errorf("%s: %v", where, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 || out == nil {
		io.Copy(io.Discard, io.LimitReader(resp.Body, maxBody))
		return resp.StatusCode, nil
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(out); err != nil {
		return resp.StatusCode, fmt.Errorf("%s: unreadable answer: %v", where, err)
	}
	return resp.StatusCode, nil
}
