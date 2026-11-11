package httpui

import (
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

// NewHostGuard validates the configured authorities once and wraps the entire
// interface, including safe GETs, before CSRF checks or route handling.
// Forwarded headers are deliberately not trusted as an authority source.
func NewHostGuard(authorities []string) (func(http.Handler) http.Handler, error) {
	if len(authorities) == 0 {
		return nil, errors.New("LIS_ALLOWED_HOSTS must not be empty")
	}
	allowed := make(map[string]bool, len(authorities))
	for _, authority := range authorities {
		normalized, ok := canonicalAuthority(strings.TrimSpace(authority))
		if !ok {
			return nil, errors.New("invalid authority in LIS_ALLOWED_HOSTS")
		}
		allowed[normalized] = true
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			authority, ok := canonicalAuthority(r.Host)
			if !ok || !allowed[authority] {
				w.Header().Set("Cache-Control", "no-store")
				http.Error(w, "Недопустимый Host LIS", http.StatusForbidden)
				return
			}
			next.ServeHTTP(w, r)
		})
	}, nil
}

func canonicalAuthority(authority string) (string, bool) {
	if authority == "" || strings.ContainsAny(authority, "/\\?#@% \t\r\n") || strings.HasSuffix(authority, ":") {
		return "", false
	}
	parsed, err := url.Parse("//" + authority)
	if err != nil || parsed.Hostname() == "" || parsed.User != nil {
		return "", false
	}
	host := strings.ToLower(parsed.Hostname())
	if ip, err := netip.ParseAddr(host); err == nil {
		host = ip.String()
	} else if !validDNSHost(host) {
		return "", false
	}
	if port := parsed.Port(); port != "" {
		value, err := strconv.Atoi(port)
		if err != nil || value < 1 || value > 65535 {
			return "", false
		}
		return net.JoinHostPort(host, strconv.Itoa(value)), true
	}
	if strings.Contains(host, ":") {
		return "[" + host + "]", true
	}
	return host, true
}

func validDNSHost(host string) bool {
	if len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, character := range label {
			if (character < 'a' || character > 'z') && (character < '0' || character > '9') && character != '-' {
				return false
			}
		}
	}
	return true
}
