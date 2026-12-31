// Package uptime checks websites from the SentriX server: is the URL answering,
// how fast, and when does its TLS certificate expire.
package uptime

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/sentrix/server/internal/security"
)

// ProbeResult is the outcome of one request to a monitored URL.
type ProbeResult struct {
	OK         bool
	StatusCode int
	LatencyMs  int
	Error      string
	CertExpiry *time.Time
	CertIssuer string
}

type ProbeFunc func(context.Context, string, time.Duration, int) ProbeResult

// ValidateURL accepts only absolute http(s) URLs with a host.
func ValidateURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, errors.New("invalid URL")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, errors.New("URL must start with http:// or https://")
	}
	if u.Host == "" {
		return nil, errors.New("URL must include a host name")
	}
	return u, nil
}

// Probe sends a GET with standard transport settings, including support for
// local test fixtures. Use ProbePublic for user-configured monitors.
func Probe(ctx context.Context, rawURL string, timeout time.Duration, expectedStatus int) ProbeResult {
	return probe(ctx, rawURL, timeout, expectedStatus, &http.Transport{Proxy: http.ProxyFromEnvironment})
}

// ProbePublic restricts every connection to a public destination.
func ProbePublic(ctx context.Context, rawURL string, timeout time.Duration, expectedStatus int) ProbeResult {
	return probe(ctx, rawURL, timeout, expectedStatus, &http.Transport{DialContext: security.DialPublic})
}

func probe(ctx context.Context, rawURL string, timeout time.Duration, expectedStatus int, transport *http.Transport) ProbeResult {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return ProbeResult{Error: "invalid URL: " + err.Error()}
	}
	req.Header.Set("User-Agent", "SentriX-Uptime/1.0")

	transport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	transport.TLSHandshakeTimeout = timeout
	transport.DisableKeepAlives = true
	client := &http.Client{
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			return nil
		},
	}

	start := time.Now()
	resp, err := client.Do(req)
	latency := int(time.Since(start).Milliseconds())
	if err != nil {
		return ProbeResult{LatencyMs: latency, Error: shortError(err)}
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 256<<10))

	res := ProbeResult{StatusCode: resp.StatusCode, LatencyMs: latency}
	if resp.TLS != nil && len(resp.TLS.PeerCertificates) > 0 {
		leaf := resp.TLS.PeerCertificates[0]
		exp := leaf.NotAfter
		res.CertExpiry = &exp
		res.CertIssuer = leaf.Issuer.CommonName
		if res.CertIssuer == "" && len(leaf.Issuer.Organization) > 0 {
			res.CertIssuer = leaf.Issuer.Organization[0]
		}
	}

	if expectedStatus > 0 {
		res.OK = resp.StatusCode == expectedStatus
		if !res.OK {
			res.Error = fmt.Sprintf("expected HTTP %d, got %d", expectedStatus, resp.StatusCode)
		}
	} else {
		res.OK = resp.StatusCode < 400
		if !res.OK {
			res.Error = fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
	}
	return res
}

func shortError(err error) string {
	msg := err.Error()
	switch {
	case errors.Is(err, context.DeadlineExceeded) || strings.Contains(msg, "Client.Timeout") || strings.Contains(msg, "deadline exceeded"):
		return "timed out"
	case strings.Contains(msg, "certificate has expired") || strings.Contains(msg, "certificate is not yet valid"):
		return "TLS certificate expired or not yet valid"
	case strings.Contains(msg, "x509:"):
		return "TLS certificate not trusted: " + msg[strings.Index(msg, "x509:")+6:]
	case strings.Contains(msg, "no such host"):
		return "DNS lookup failed (no such host)"
	case strings.Contains(msg, "connection refused"):
		return "connection refused"
	}
	if len(msg) > 300 {
		msg = msg[:300]
	}
	return msg
}
