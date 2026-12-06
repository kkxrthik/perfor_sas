package security

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"
)

type stubResolver struct {
	results map[string][]net.IPAddr
	err     error
}

func (s *stubResolver) LookupIPAddr(_ context.Context, host string) ([]net.IPAddr, error) {
	if s.err != nil {
		return nil, s.err
	}
	ips, ok := s.results[host]
	if !ok {
		return nil, errors.New("no such host")
	}
	return ips, nil
}

func TestValidateTargetAllowsPublicEndpoints(t *testing.T) {
	resolver := &stubResolver{
		results: map[string][]net.IPAddr{
			"api.example.com": {{IP: net.ParseIP("93.184.216.34")}},
		},
	}
	validator := NewURLValidatorWithResolver(resolver, time.Second)

	normalized, addrs, err := validator.ValidateTarget(context.Background(), "HTTPS://api.example.com:8443/v1/users?active=true")
	if err != nil {
		t.Fatalf("ValidateTarget() unexpected error: %v", err)
	}
	if normalized != "https://api.example.com:8443/v1/users?active=true" {
		t.Errorf("normalized URL = %q", normalized)
	}
	if len(addrs) != 1 || addrs[0].String() != "93.184.216.34" {
		t.Errorf("unexpected resolved addrs: %v", addrs)
	}
}

func TestValidateTargetRejectsInvalidURLsAndCredentials(t *testing.T) {
	validator := NewURLValidatorWithResolver(&stubResolver{}, time.Second)

	invalidCases := []string{
		"",
		"not-a-url",
		"ftp://example.com/resource",
		"file:///etc/passwd",
		"http://user:secret@api.example.com/login",
		"https:///missing-host",
		"https://api.example.com:99999/test",
	}

	for _, raw := range invalidCases {
		if _, _, err := validator.ValidateTarget(context.Background(), raw); !errors.Is(err, ErrInvalidURL) {
			t.Errorf("ValidateTarget(%q) error = %v, want ErrInvalidURL", raw, err)
		}
	}
}

func TestValidateTargetBlocksSSRF(t *testing.T) {
	resolver := &stubResolver{
		results: map[string][]net.IPAddr{
			"rebind-loopback.example.com": {{IP: net.ParseIP("127.0.0.1")}},
			"rebind-private.example.com":  {{IP: net.ParseIP("10.0.1.5")}},
			"rebind-metadata.example.com": {{IP: net.ParseIP("169.254.169.254")}},
			"mixed-ips.example.com": {
				{IP: net.ParseIP("93.184.216.34")},
				{IP: net.ParseIP("192.168.1.10")},
			},
		},
	}
	validator := NewURLValidatorWithResolver(resolver, time.Second)

	blockedTargets := []string{
		"http://localhost:8080/health",
		"http://sub.localhost/admin",
		"http://127.0.0.1:8080/health",
		"http://[::1]:8080/health",
		"http://[::ffff:127.0.0.1]/health",
		"http://10.0.0.1/internal",
		"http://172.16.5.4/internal",
		"http://192.168.1.1/admin",
		"http://169.254.169.254/latest/meta-data/",
		"http://metadata.google.internal/computeMetadata/v1/",
		"http://[fd00:ec2::254]/latest/meta-data/",
		"http://100.100.100.200/latest/meta-data/",
		"http://0.0.0.0:8080/",
		"https://rebind-loopback.example.com/hook",
		"https://rebind-private.example.com/hook",
		"https://rebind-metadata.example.com/hook",
		"https://mixed-ips.example.com/hook",
	}

	for _, target := range blockedTargets {
		if _, _, err := validator.ValidateTarget(context.Background(), target); !errors.Is(err, ErrSSRFBlocked) {
			t.Errorf("ValidateTarget(%q) error = %v, want ErrSSRFBlocked", target, err)
		}
	}
}

func TestRevalidateForExecutionCatchesDNSRebinding(t *testing.T) {
	resolver := &stubResolver{
		results: map[string][]net.IPAddr{
			"dynamic.example.com": {{IP: net.ParseIP("93.184.216.34")}},
		},
	}
	validator := NewURLValidatorWithResolver(resolver, time.Second)

	if _, _, err := validator.ValidateTarget(context.Background(), "https://dynamic.example.com/api"); err != nil {
		t.Fatalf("initial ValidateTarget() failed: %v", err)
	}

	// Simulate DNS rebinding to AWS metadata IP before test execution.
	resolver.results["dynamic.example.com"] = []net.IPAddr{{IP: net.ParseIP("169.254.169.254")}}

	if _, err := validator.RevalidateForExecution(context.Background(), "https://dynamic.example.com/api"); !errors.Is(err, ErrSSRFBlocked) {
		t.Fatalf("RevalidateForExecution() error = %v, want ErrSSRFBlocked", err)
	}
}
