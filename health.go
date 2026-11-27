package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sync"
	"time"
)

const (
	probeTimeout          = 3 * time.Second
	maxConcurrentProbes   = 10
	healthCheckInterval   = 60 * time.Second
	responseHeaderTimeout = 4 * time.Second
)

// probeRedirectPolicy stops at HTTPS->HTTP downgrades (which usually land on a closed port) and after 10 hops.
func probeRedirectPolicy(req *http.Request, via []*http.Request) error {
	if len(via) > 0 && via[0].URL.Scheme == "https" && req.URL.Scheme == "http" {
		return http.ErrUseLastResponse
	}
	if len(via) >= 10 {
		return http.ErrUseLastResponse
	}
	return nil
}

// clientSet holds the HTTP clients for one config generation: strict ones (system roots plus tls_ca_file) and
// insecure ones for targets that opt in with insecure: true.
type clientSet struct {
	probe, probeInsecure *http.Client
	fetch, fetchInsecure *http.Client
	transports           []*http.Transport
}

func newClientSet(caFile string) (*clientSet, error) {
	var roots *x509.CertPool // nil means the system roots
	if caFile != "" {
		pem, err := os.ReadFile(caFile)
		if err != nil {
			return nil, fmt.Errorf("tls_ca_file: %w", errors.Unwrap(err))
		}
		roots, err = x509.SystemCertPool()
		if err != nil {
			roots = x509.NewCertPool()
		}
		if !roots.AppendCertsFromPEM(pem) {
			return nil, errors.New("tls_ca_file: no PEM certificates found")
		}
	}
	strict, insecure := newTransport(roots, false), newTransport(nil, true)
	return &clientSet{
		probe:         &http.Client{Timeout: probeTimeout, Transport: strict, CheckRedirect: probeRedirectPolicy},
		probeInsecure: &http.Client{Timeout: probeTimeout, Transport: insecure, CheckRedirect: probeRedirectPolicy},
		fetch:         &http.Client{Timeout: widgetFetchTimeout, Transport: strict},
		fetchInsecure: &http.Client{Timeout: widgetFetchTimeout, Transport: insecure},
		transports:    []*http.Transport{strict, insecure},
	}, nil
}

func newTransport(roots *x509.CertPool, insecure bool) *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.MaxIdleConnsPerHost = 4
	t.ResponseHeaderTimeout = responseHeaderTimeout
	t.TLSClientConfig = &tls.Config{
		RootCAs:            roots,
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: insecure, //nolint:gosec // only used for targets that set insecure: true
	}
	return t
}

func (c *clientSet) probeFor(insecure bool) *http.Client {
	if insecure {
		return c.probeInsecure
	}
	return c.probe
}

func (c *clientSet) fetchFor(insecure bool) *http.Client {
	if insecure {
		return c.fetchInsecure
	}
	return c.fetch
}

func (c *clientSet) closeIdle() {
	for _, t := range c.transports {
		t.CloseIdleConnections()
	}
}

// checkHealth probes every service once. Any response below 500 counts as up (401/403/404 still prove it's alive).
func checkHealth(ctx context.Context, rt *Runtime) map[string]ServiceStatus {
	status := make(map[string]ServiceStatus)
	var (
		wg  sync.WaitGroup
		mu  sync.Mutex
		sem = make(chan struct{}, maxConcurrentProbes)
	)
	for _, s := range rt.Config.Services {
		if s.URL == "" {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-sem }()

			st := probe(ctx, rt.clients.probeFor(s.Insecure), s.URL, rt.Config.ShowPing)
			mu.Lock()
			status[s.URL] = st
			mu.Unlock()
		}()
	}
	wg.Wait()
	return status
}

func probe(ctx context.Context, c *http.Client, url string, withLatency bool) ServiceStatus {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return ServiceStatus{}
	}
	start := time.Now()
	resp, err := c.Do(req)
	if err != nil {
		return ServiceStatus{}
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	resp.Body.Close()
	st := ServiceStatus{IsUp: resp.StatusCode < 500}
	if withLatency && st.IsUp {
		st.Latency = max(1, int(time.Since(start).Milliseconds()))
	}
	return st
}
