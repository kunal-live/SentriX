package uptime

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestValidateURL(t *testing.T) {
	for _, bad := range []string{"", "ftp://x", "example.com", "http://", "javascript:alert(1)"} {
		if _, err := ValidateURL(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if _, err := ValidateURL(" https://code.example.com/health "); err != nil {
		t.Errorf("valid URL rejected: %v", err)
	}
}

func TestProbe(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/down" {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Write([]byte("ok"))
	}))
	defer srv.Close()

	ctx := context.Background()
	if r := Probe(ctx, srv.URL+"/", 5*time.Second, 0); !r.OK || r.StatusCode != 200 {
		t.Fatalf("up: %+v", r)
	}
	if r := Probe(ctx, srv.URL+"/down", 5*time.Second, 0); r.OK || r.Error != "HTTP 503" {
		t.Fatalf("down: %+v", r)
	}
	if r := Probe(ctx, srv.URL+"/down", 5*time.Second, 503); !r.OK {
		t.Fatalf("expected status 503 should be OK: %+v", r)
	}
}

func TestProbeRejectsUntrustedCert(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	r := Probe(context.Background(), srv.URL, 5*time.Second, 0)
	if r.OK || !strings.Contains(r.Error, "TLS certificate") {
		t.Fatalf("self-signed cert should fail: %+v", r)
	}
}

func TestProbePublicBlocksLoopback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("public probe reached a loopback HTTP server")
	}))
	defer srv.Close()

	result := ProbePublic(context.Background(), srv.URL, 5*time.Second, 0)
	if result.OK || !strings.Contains(result.Error, "destination blocked") {
		t.Fatalf("expected loopback to be blocked: %+v", result)
	}
}
