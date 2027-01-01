package netguard

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestControlRefusesLinkLocalAndMetadataAddresses(t *testing.T) {
	t.Parallel()
	for _, addr := range []string{"169.254.169.254:80", "[fe80::1]:443", "[::ffff:169.254.169.254]:80", "100.100.100.200:80", "[fd00:ec2::254]:80", "[ff02::1]:80"} {
		if err := Control("tcp", addr, nil); err == nil {
			t.Errorf("%s must be refused", addr)
		}
	}
	for _, addr := range []string{"10.0.0.5:8081", "127.0.0.1:80", "203.0.113.7:443", "100.100.100.201:80", "[::1]:80", "nexus.example:443"} {
		if err := Control("tcp", addr, nil); err != nil {
			t.Errorf("%s: %v", addr, err)
		}
	}
	if err := Control("tcp", "no-port", nil); err == nil {
		t.Error("malformed address must be refused")
	}
}

func TestTransportDialsThroughTheGuard(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	defer srv.Close()
	tr := Transport(time.Second, time.Second, 2)
	tr.Proxy = nil
	client := &http.Client{Transport: tr}
	resp, err := client.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent || tr.MaxIdleConnsPerHost != 2 || tr.ResponseHeaderTimeout != time.Second {
		t.Fatalf("status %d, transport %+v", resp.StatusCode, tr)
	}
	_, err = tr.DialContext(context.Background(), "tcp", net.JoinHostPort("169.254.169.254", "80"))
	if err == nil || !strings.Contains(err.Error(), "refused") {
		t.Fatalf("dial to metadata address = %v", err)
	}
}
