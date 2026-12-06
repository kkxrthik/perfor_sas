package security

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

var (
	// ErrInvalidURL indicates a syntactically invalid or unsupported endpoint URL.
	ErrInvalidURL = errors.New("invalid endpoint URL")
	// ErrSSRFBlocked indicates a target destination resolves to or targets a restricted network.
	ErrSSRFBlocked = errors.New("endpoint URL targets a restricted or internal network")
)

// IPResolver resolves hostnames to IP addresses for SSRF validation and DNS rebinding checks.
type IPResolver interface {
	LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error)
}

type defaultResolver struct{}

func (defaultResolver) LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error) {
	return net.DefaultResolver.LookupIPAddr(ctx, host)
}

var blockedHostnames = map[string]struct{}{
	"localhost":                {},
	"localhost.localdomain":    {},
	"metadata":                 {},
	"metadata.google.internal": {},
	"metadata.goog":            {},
	"instance-data":            {},
}

var extraBlockedPrefixes = mustParsePrefixes(
	"0.0.0.0/8",          // "This" network (RFC 1122)
	"100.64.0.0/10",      // Shared Address Space / CGNAT (RFC 6598), includes Alibaba metadata 100.100.100.200
	"169.254.0.0/16",     // Link-local & cloud metadata (AWS/GCP/Azure 169.254.169.254, ECS 169.254.170.2)
	"192.0.0.0/24",       // IETF protocol assignments
	"192.0.2.0/24",       // TEST-NET-1
	"198.18.0.0/15",      // Benchmarking
	"198.51.100.0/24",    // TEST-NET-2
	"203.0.113.0/24",     // TEST-NET-3
	"240.0.0.0/4",        // Reserved for future use
	"255.255.255.255/32", // Limited broadcast
	"fc00::/7",           // IPv6 Unique Local Addresses (includes fd00:ec2::254)
	"fe80::/10",          // IPv6 Link-Local
	"ff00::/8",           // IPv6 Multicast
	"2001:db8::/32",      // IPv6 Documentation
)

func mustParsePrefixes(cidrs ...string) []netip.Prefix {
	prefixes := make([]netip.Prefix, 0, len(cidrs))
	for _, cidr := range cidrs {
		prefixes = append(prefixes, netip.MustParsePrefix(cidr))
	}
	return prefixes
}

// URLValidator validates HTTP(S) target URLs and guards against SSRF and DNS rebinding.
type URLValidator struct {
	resolver      IPResolver
	lookupTimeout time.Duration
}

// NewURLValidator creates a URLValidator using the system DNS resolver.
func NewURLValidator() *URLValidator {
	return NewURLValidatorWithResolver(defaultResolver{}, 3*time.Second)
}

// NewURLValidatorWithResolver creates a URLValidator with a custom resolver (useful for tests).
func NewURLValidatorWithResolver(resolver IPResolver, timeout time.Duration) *URLValidator {
	if resolver == nil {
		resolver = defaultResolver{}
	}
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	return &URLValidator{
		resolver:      resolver,
		lookupTimeout: timeout,
	}
}

// ValidateTarget parses rawURL, verifies it is safe public HTTP/HTTPS, resolves DNS,
// and ensures no resolved IP falls within loopback, private, link-local, or metadata ranges.
// Returns the normalized URL string and the validated IP addresses.
func (v *URLValidator) ValidateTarget(ctx context.Context, rawURL string) (string, []netip.Addr, error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" || len(trimmed) > 2048 {
		return "", nil, fmt.Errorf("%w: URL must be between 1 and 2048 characters", ErrInvalidURL)
	}

	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", nil, fmt.Errorf("%w: %v", ErrInvalidURL, err)
	}

	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", nil, fmt.Errorf("%w: only http and https schemes are allowed", ErrInvalidURL)
	}
	if parsed.User != nil {
		return "", nil, fmt.Errorf("%w: embedded credentials are not allowed in endpoint URL", ErrInvalidURL)
	}

	host := strings.TrimSpace(parsed.Hostname())
	if host == "" {
		return "", nil, fmt.Errorf("%w: host is required", ErrInvalidURL)
	}

	if portStr := parsed.Port(); portStr != "" {
		p, err := strconv.Atoi(portStr)
		if err != nil || p < 1 || p > 65535 {
			return "", nil, fmt.Errorf("%w: invalid port", ErrInvalidURL)
		}
	}

	if isBlockedHostname(host) {
		return "", nil, fmt.Errorf("%w: host %q is blocked", ErrSSRFBlocked, host)
	}

	addrs, err := v.resolveAndValidateHost(ctx, host)
	if err != nil {
		return "", nil, err
	}

	parsed.Scheme = scheme
	return parsed.String(), addrs, nil
}

// RevalidateForExecution re-resolves and re-validates a stored endpoint URL immediately prior
// to test execution to mitigate DNS rebinding attacks.
func (v *URLValidator) RevalidateForExecution(ctx context.Context, targetURL string) ([]netip.Addr, error) {
	_, addrs, err := v.ValidateTarget(ctx, targetURL)
	return addrs, err
}

// NewSafeDialContext returns a DialContext function that resolves DNS, rejects restricted IPs,
// and connects directly to a validated IP address to prevent TOCTOU DNS rebinding.
func (v *URLValidator) NewSafeDialContext(dialer *net.Dialer) func(ctx context.Context, network, addr string) (net.Conn, error) {
	if dialer == nil {
		dialer = &net.Dialer{Timeout: 10 * time.Second}
	}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		if isBlockedHostname(host) {
			return nil, fmt.Errorf("%w: host %q is blocked", ErrSSRFBlocked, host)
		}
		ips, err := v.resolveAndValidateHost(ctx, host)
		if err != nil {
			return nil, err
		}
		var lastErr error
		for _, ip := range ips {
			target := net.JoinHostPort(ip.String(), port)
			conn, dialErr := dialer.DialContext(ctx, network, target)
			if dialErr == nil {
				return conn, nil
			}
			lastErr = dialErr
		}
		if lastErr == nil {
			return nil, fmt.Errorf("%w: no reachable validated IP for %q", ErrSSRFBlocked, host)
		}
		return nil, lastErr
	}
}

func (v *URLValidator) resolveAndValidateHost(ctx context.Context, host string) ([]netip.Addr, error) {
	if addr, err := netip.ParseAddr(host); err == nil {
		unmapped := addr.Unmap()
		if IsBlockedIP(unmapped) {
			return nil, fmt.Errorf("%w: IP address %s is not permitted", ErrSSRFBlocked, unmapped)
		}
		return []netip.Addr{unmapped}, nil
	}

	lookupCtx, cancel := context.WithTimeout(ctx, v.lookupTimeout)
	defer cancel()

	resolved, err := v.resolver.LookupIPAddr(lookupCtx, host)
	if err != nil {
		return nil, fmt.Errorf("%w: failed to resolve host %q", ErrInvalidURL, host)
	}
	if len(resolved) == 0 {
		return nil, fmt.Errorf("%w: host %q resolved to no IP addresses", ErrInvalidURL, host)
	}

	validAddrs := make([]netip.Addr, 0, len(resolved))
	for _, entry := range resolved {
		addr, ok := netip.AddrFromSlice(entry.IP)
		if !ok {
			return nil, fmt.Errorf("%w: invalid resolved IP for host %q", ErrSSRFBlocked, host)
		}
		unmapped := addr.Unmap()
		if IsBlockedIP(unmapped) {
			return nil, fmt.Errorf("%w: resolved IP %s for host %q is restricted", ErrSSRFBlocked, unmapped, host)
		}
		validAddrs = append(validAddrs, unmapped)
	}

	return validAddrs, nil
}

// IsBlockedIP reports whether ip falls into loopback, private, link-local, metadata, or reserved ranges.
func IsBlockedIP(addr netip.Addr) bool {
	if !addr.IsValid() {
		return true
	}
	addr = addr.Unmap()

	if addr.IsLoopback() ||
		addr.IsPrivate() ||
		addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() ||
		addr.IsInterfaceLocalMulticast() ||
		addr.IsMulticast() ||
		addr.IsUnspecified() {
		return true
	}

	for _, prefix := range extraBlockedPrefixes {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

func isBlockedHostname(host string) bool {
	normalized := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if _, blocked := blockedHostnames[normalized]; blocked {
		return true
	}
	if strings.HasSuffix(normalized, ".localhost") || strings.HasSuffix(normalized, ".internal") {
		return true
	}
	return false
}
