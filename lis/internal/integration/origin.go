// Package integration owns HIS connection use cases and transport-independent ports.
package integration

import (
	"net/url"
	"strconv"
	"strings"
)

type Origin struct{ value string }

func (o Origin) String() string { return o.value }
func (o Origin) FHIR() string   { return o.value + "/fhir" }

func ParseOrigin(input string) (Origin, error) {
	u, err := url.Parse(strings.TrimSpace(input))
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawPath != "" || u.Opaque != "" || strings.Contains(input, "#") || strings.HasSuffix(u.Host, ":") {
		return Origin{}, ErrInvalidOrigin
	}
	if u.Path != "" && u.Path != "/" && u.Path != "/fhir" && u.Path != "/fhir/" {
		return Origin{}, ErrInvalidOrigin
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return Origin{}, ErrInvalidOrigin
		}
	}
	u.Host = strings.ToLower(u.Host)
	u.Path = ""
	u.RawPath = ""
	return Origin{value: u.String()}, nil
}
