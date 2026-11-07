// Package integration owns HIS connection use cases and transport-independent ports.
package integration

import (
	"errors"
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
		return Origin{}, errors.New("Укажите HTTPS-адрес HIS без credentials, query и fragment")
	}
	if u.Path != "" && u.Path != "/" && u.Path != "/fhir" && u.Path != "/fhir/" {
		return Origin{}, errors.New("Адрес HIS должен оканчиваться на /fhir или содержать только origin")
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return Origin{}, errors.New("Недопустимый порт HIS")
		}
	}
	u.Host = strings.ToLower(u.Host)
	u.Path = ""
	u.RawPath = ""
	return Origin{value: u.String()}, nil
}
