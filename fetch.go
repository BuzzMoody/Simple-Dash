package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
)

var (
	ErrNoURL        = errors.New("url is required")
	errExpectedJSON = errors.New("expected JSON, got HTML (login page or wrong URL?)")
)

// HTTPStatusError is returned when an upstream answers with a 4xx or 5xx status.
type HTTPStatusError struct{ Code int }

func (e *HTTPStatusError) Error() string { return fmt.Sprintf("upstream returned HTTP %d", e.Code) }

const maxBody = 4 << 20 // 4 MiB per upstream response

// newRequest builds a request. A URL that does not parse is reported without echoing it.
func newRequest(ctx context.Context, method, rawURL string, body io.Reader, hdr http.Header) (*http.Request, error) {
	if rawURL == "" {
		return nil, ErrNoURL
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		return nil, redactURLError(err)
	}
	if hdr != nil {
		maps.Copy(req.Header, hdr)
	}
	return req, nil
}

// do sends req and returns the body. It caps the body size, drains error bodies so the connection can be reused, and
// strips query strings (where some APIs take credentials) from transport errors before they can reach a log.
func do(c *http.Client, req *http.Request) ([]byte, *http.Response, error) {
	resp, err := c.Do(req)
	if err != nil {
		return nil, nil, redactURLError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil, resp, &HTTPStatusError{Code: resp.StatusCode}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return nil, resp, redactURLError(err)
	}
	if len(body) > maxBody {
		return nil, resp, fmt.Errorf("response exceeds %d bytes", maxBody)
	}
	return body, resp, nil
}

func fetchBody(ctx context.Context, c *http.Client, rawURL string, hdr http.Header) ([]byte, error) {
	req, err := newRequest(ctx, http.MethodGet, rawURL, nil, hdr)
	if err != nil {
		return nil, err
	}
	body, _, err := do(c, req)
	return body, err
}

func fetchJSON[T any](ctx context.Context, c *http.Client, rawURL string, hdr http.Header) (T, error) {
	body, err := fetchBody(ctx, c, rawURL, hdr)
	if err != nil {
		var zero T
		return zero, err
	}
	return decodeJSON[T](body)
}

func decodeJSON[T any](body []byte) (T, error) {
	var out T
	if err := json.Unmarshal(body, &out); err != nil {
		if bytes.HasPrefix(bytes.TrimSpace(body), []byte("<")) {
			return out, errExpectedJSON
		}
		return out, fmt.Errorf("decode response: %w", err)
	}
	return out, nil
}

// redactURLError replaces the query string in a *url.Error, which net/http otherwise prints in full (it only hides
// userinfo passwords), e.g. Pi-hole v5's ?auth=KEY.
func redactURLError(err error) error {
	var ue *url.Error
	if !errors.As(err, &ue) {
		return err
	}
	u, perr := url.Parse(ue.URL)
	if perr != nil {
		return &url.Error{Op: ue.Op, URL: "[invalid url]", Err: ue.Err}
	}
	if u.RawQuery == "" && u.User == nil {
		return err
	}
	if u.RawQuery != "" {
		u.RawQuery = "[redacted]"
	}
	u.User = nil
	return &url.Error{Op: ue.Op, URL: u.String(), Err: ue.Err}
}

// userSafeError maps an error to a short phrase that is safe to show in the dashboard.
func userSafeError(err error) string {
	var (
		se      *HTTPStatusError
		certErr *tls.CertificateVerificationError
		netErr  net.Error
		opErr   *net.OpError
		dnsErr  *net.DNSError
	)
	switch {
	case errors.As(err, &se):
		switch se.Code {
		case http.StatusUnauthorized, http.StatusForbidden:
			return fmt.Sprintf("HTTP %d – check the API key or credentials", se.Code)
		case http.StatusNotFound:
			return "HTTP 404 – check the URL path"
		}
		return fmt.Sprintf("HTTP %d from upstream", se.Code)
	case errors.Is(err, ErrNoURL):
		return "No URL configured"
	case errors.Is(err, errExpectedJSON):
		return "Got a web page instead of JSON – check the URL"
	case errors.As(err, &certErr):
		return "TLS certificate not trusted – set insecure: true or tls_ca_file"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &netErr) && netErr.Timeout():
		return "Timed out"
	case errors.As(err, &dnsErr):
		return "Host not found"
	case errors.As(err, &opErr):
		return "Connection failed"
	case errors.Is(err, errAuthFailed):
		return "Login failed – check the credentials"
	}
	return "Fetch failed"
}

var errAuthFailed = errors.New("authentication failed")
