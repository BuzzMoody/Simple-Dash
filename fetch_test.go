package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRedactURLErrorHidesQueryAndUserinfo(t *testing.T) {
	c := &http.Client{Timeout: time.Second}
	// Port 1 on localhost refuses connections; the resulting *url.Error used to carry the full URL.
	_, err := fetchBody(context.Background(), c, "http://user:pw@127.0.0.1:1/admin/api.php?summaryRaw&auth=SECRETKEY", nil)
	if err == nil {
		t.Fatal("expected a connection error")
	}
	msg := fmt.Sprint(err)
	if strings.Contains(msg, "SECRETKEY") || strings.Contains(msg, "pw") {
		t.Errorf("credential leaked into error: %s", msg)
	}
	if !strings.Contains(msg, "127.0.0.1:1/admin/api.php") {
		t.Errorf("host and path should stay for debugging: %s", msg)
	}
}

func TestRedactURLErrorUnparsableURL(t *testing.T) {
	_, err := fetchBody(context.Background(), http.DefaultClient, "http://[::1/x?auth=SECRET", nil)
	if err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Errorf("unparsable URL should be reported without echoing it, got %v", err)
	}
}

func TestFetchJSONErrors(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/html":
			w.Write([]byte("<!DOCTYPE html><html><body>Login</body></html>"))
		case "/big":
			w.Write([]byte(`"`))
			w.Write([]byte(strings.Repeat("a", maxBody+10)))
		case "/401":
			http.Error(w, "nope", http.StatusUnauthorized)
		default:
			w.Write([]byte(`{"n":1}`))
		}
	}))
	defer ts.Close()
	ctx := context.Background()

	if v, err := fetchJSON[struct{ N int }](ctx, ts.Client(), ts.URL+"/ok", nil); err != nil || v.N != 1 {
		t.Errorf("ok: %v %v", v, err)
	}
	if _, err := fetchJSON[struct{}](ctx, ts.Client(), ts.URL+"/html", nil); !errors.Is(err, errExpectedJSON) {
		t.Errorf("html: want errExpectedJSON, got %v", err)
	}
	if _, err := fetchJSON[struct{}](ctx, ts.Client(), ts.URL+"/big", nil); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Errorf("big: want size error, got %v", err)
	}
	var se *HTTPStatusError
	if _, err := fetchJSON[struct{}](ctx, ts.Client(), ts.URL+"/401", nil); !errors.As(err, &se) || se.Code != 401 {
		t.Errorf("401: want *HTTPStatusError{401}, got %v", err)
	}
	if _, err := fetchJSON[struct{}](ctx, ts.Client(), "", nil); !errors.Is(err, ErrNoURL) {
		t.Errorf("empty url: want ErrNoURL, got %v", err)
	}
}

func TestUserSafeError(t *testing.T) {
	tests := []struct {
		err  error
		want string
	}{
		{&HTTPStatusError{Code: 401}, "HTTP 401 – check the API key or credentials"},
		{fmt.Errorf("wrapped: %w", &HTTPStatusError{Code: 404}), "HTTP 404 – check the URL path"},
		{&HTTPStatusError{Code: 502}, "HTTP 502 from upstream"},
		{context.DeadlineExceeded, "Timed out"},
		{ErrNoURL, "No URL configured"},
		{errExpectedJSON, "Got a web page instead of JSON – check the URL"},
		{fmt.Errorf("pihole: %w", errAuthFailed), "Login failed – check the credentials"},
		{errors.New("something with http://secret@host/?k=v"), "Fetch failed"},
	}
	for _, tt := range tests {
		if got := userSafeError(tt.err); got != tt.want {
			t.Errorf("userSafeError(%v) = %q, want %q", tt.err, got, tt.want)
		}
	}
}
