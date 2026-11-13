package fhir

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"laboratory-information-system/lis/internal/fhirlog"
	"laboratory-information-system/lis/internal/integration"
)

type AccessProvider interface {
	Access(context.Context, integration.Snapshot) (string, error)
}
type Client struct {
	http    *http.Client
	tokens  AccessProvider
	journal *fhirlog.Journal
}

// New creates a transport dedicated to medical resources. Credential acquisition
// stays behind AccessProvider and receives the same immutable operation snapshot.
func New(ca []byte, tokens AccessProvider) (*Client, error) {
	if tokens == nil {
		return nil, badInput()
	}
	roots, err := x509.SystemCertPool()
	if err != nil {
		roots = x509.NewCertPool()
	}
	if len(ca) > 0 && !roots.AppendCertsFromPEM(ca) {
		return nil, badInput()
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots}
	return &Client{tokens: tokens, http: &http.Client{Transport: transport, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

func validSnapshot(snapshot integration.Snapshot) bool {
	origin, err := integration.ParseOrigin(snapshot.Origin.String())
	return err == nil && origin.String() == snapshot.Origin.String() && validID(snapshot.EndpointID) && snapshot.Version > 0
}

// safeURL is also used for self/next/fullUrl/Location. Only the exact expected
// path at the selected HTTPS origin is allowed; URL references are never fetched
// before validation, and query data is permitted only for search links.
func safeURL(snapshot integration.Snapshot, path, raw string, query bool) (*url.URL, error) {
	return safeURLAt(snapshot, path, raw, query, path)
}

func safeURLAt(snapshot integration.Snapshot, path, raw string, query bool, basePath string) (*url.URL, error) {
	if !validSnapshot(snapshot) || len(raw) > 8192 {
		return nil, badInput()
	}
	base, _ := url.Parse(snapshot.Origin.String() + basePath)
	reference, err := url.Parse(raw)
	if err != nil || reference.User != nil || reference.Fragment != "" || strings.Contains(raw, "#") || reference.Opaque != "" || reference.RawPath != "" || strings.ContainsAny(reference.Path, "\\") || strings.Contains(reference.EscapedPath(), "%") {
		return nil, invalid()
	}
	for _, segment := range strings.Split(reference.Path, "/") {
		if segment == "." || segment == ".." {
			return nil, invalid()
		}
	}
	target := base.ResolveReference(reference)
	if !sameHTTPSOrigin(target, base) || target.Path != path || (!query && (target.RawQuery != "" || target.ForceQuery)) {
		return nil, invalid()
	}
	if _, err = url.ParseQuery(target.RawQuery); err != nil {
		return nil, invalid()
	}
	return target, nil
}

func transportError(err error, post bool) *Error {
	code := "network"
	var cert *tls.CertificateVerificationError
	var timeout net.Error
	switch {
	case errors.As(err, &cert):
		code = "tls_verification_failed"
	case errors.Is(err, context.Canceled):
		code = "canceled"
	case errors.As(err, &timeout) && timeout.Timeout():
		code = "timeout"
	}
	return &Error{Kind: "transport", Code: code, UnknownOutcome: post}
}

func (c *Client) request(ctx context.Context, snapshot integration.Snapshot, method string, target *url.URL, body []byte, want int) (out []byte, outHeaders http.Header, resultErr error) {
	span := c.journal.Begin()
	exchange := fhirlog.Exchange{EndpointID: snapshot.EndpointID, Method: method, URL: target.String(), Accept: "application/fhir+json", RequestBody: body}
	if method == http.MethodPost {
		exchange.RequestContentType = "application/fhir+json"
		exchange.Prefer = "return=representation"
	}
	var access string
	defer func() {
		if resultErr != nil {
			var failure *Error
			if errors.As(resultErr, &failure) {
				exchange.Failure = failure.Error()
				exchange.UnknownOutcome = failure.UnknownOutcome
			} else {
				exchange.Failure = "Не удалось выполнить запрос"
			}
		}
		c.journal.Record(span, exchange, access)
	}()

	post := method == http.MethodPost
	if len(body) > 64<<10 {
		return nil, nil, badInput()
	}
	if ctx.Err() != nil {
		return nil, nil, transportError(ctx.Err(), false)
	}
	var err error
	access, err = c.tokens.Access(ctx, snapshot)
	if err != nil || access == "" || strings.ContainsAny(access, "\r\n") {
		return nil, nil, &Error{Kind: "credentials", Code: "access_unavailable"}
	}
	req, err := http.NewRequestWithContext(ctx, method, target.String(), bytes.NewReader(body))
	if err != nil {
		return nil, nil, badInput()
	}
	req.Header.Set("Accept", "application/fhir+json")
	req.Header.Set("Authorization", "Bearer "+access)
	if post {
		req.Header.Set("Content-Type", "application/fhir+json")
		req.Header.Set("Prefer", "return=representation")
	}
	req.GetBody = nil // Never let a redirect or retry mechanism replay a medical POST.
	exchange.Authenticated = true
	exchange.Sent = true
	response, err := c.http.Do(req)
	if err != nil {
		return nil, nil, transportError(err, post)
	}
	defer response.Body.Close()
	exchange.Status = response.StatusCode
	exchange.ResponseContentType = response.Header.Get("Content-Type")
	exchange.Location = response.Header.Get("Location")
	raw, err := io.ReadAll(io.LimitReader(response.Body, (4<<20)+1))
	exchange.ResponseBody = raw
	if err != nil {
		return nil, nil, &Error{Kind: "transport", HTTPStatus: response.StatusCode, Code: "incomplete_response", UnknownOutcome: post}
	}
	if len(raw) > 4<<20 {
		return nil, nil, &Error{Kind: "protocol", HTTPStatus: response.StatusCode, Code: "response_too_large", UnknownOutcome: post}
	}
	media, _, err := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if response.StatusCode != want {
		return nil, nil, outcomeError(response.StatusCode, raw, post, err == nil && media == "application/fhir+json")
	}
	if err != nil || media != "application/fhir+json" {
		return nil, nil, &Error{Kind: "protocol", HTTPStatus: response.StatusCode, Code: "invalid_content_type", UnknownOutcome: post}
	}
	return raw, response.Header, nil
}

func knownRejection(status int) bool {
	switch status {
	case 400, 401, 403, 404, 409, 413, 415, 429:
		return true
	}
	return false
}

func outcomeError(status int, data []byte, post, contentTypeOK bool) *Error {
	result := &Error{Kind: "protocol", HTTPStatus: status, Code: "invalid_operation_outcome", UnknownOutcome: post}
	var outcome OperationOutcome
	if !contentTypeOK || decode(data, &outcome) != nil || outcome.ResourceType != "OperationOutcome" || len(outcome.Issue) == 0 {
		return result
	}
	expected := map[int]string{400: "invalid", 401: "login", 403: "forbidden", 404: "not-found", 409: "conflict", 413: "too-costly", 415: "not-supported", 429: "throttled", 500: "exception"}
	allowed := map[int][]string{400: {"invalid_resource", "invalid_search", "invalid_reference"}, 401: {"unauthorized"}, 403: {"forbidden"}, 404: {"not_found"}, 409: {"result_already_exists", "state_conflict"}, 413: {"request_too_large"}, 415: {"unsupported_media_type"}, 429: {"rate_limited"}, 500: {"internal_error"}}
	for _, issue := range outcome.Issue {
		if issue.Severity != "error" || issue.Code != expected[status] {
			continue
		}
		for _, coding := range issue.Details.Coding {
			if coding.System != "urn:medsoft:lab3:error" {
				continue
			}
			for _, code := range allowed[status] {
				if coding.Code == code {
					result.Kind = "http"
					result.Code = code
					result.FHIRCode = issue.Code
					result.UnknownOutcome = post && !knownRejection(status)
					return result
				}
			}
		}
	}
	// Never expose remote diagnostics or retain the original response in an error.
	return result
}

// HTTPS origins compare canonical hostname and effective port, not raw Host.
// An omitted port and explicit 443 refer to the same origin; other ports do not.
func sameHTTPSOrigin(left, right *url.URL) bool {
	if left.Scheme != "https" || right.Scheme != "https" {
		return false
	}
	hostname := func(value *url.URL) string {
		name := strings.ToLower(value.Hostname())
		if address, err := netip.ParseAddr(name); err == nil {
			return address.String()
		}
		return name
	}
	port := func(value *url.URL) int {
		if value.Port() == "" {
			return 443
		}
		number, err := strconv.Atoi(value.Port())
		if err != nil || number < 1 || number > 65535 {
			return 0
		}
		return number
	}
	l, r := port(left), port(right)
	return l != 0 && r != 0 && l == r && hostname(left) == hostname(right)
}
