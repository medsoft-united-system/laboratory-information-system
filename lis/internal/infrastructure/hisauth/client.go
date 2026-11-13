// Package hisauth implements the C2 technical JSON API and metadata probe.
package hisauth

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"laboratory-information-system/lis/internal/fhirlog"
	"laboratory-information-system/lis/internal/integration"
)

type Client struct {
	http    *http.Client
	journal *fhirlog.Journal
}

func New(ca []byte) (*Client, error) {
	roots, err := x509.SystemCertPool()
	if err != nil {
		roots = x509.NewCertPool()
	}
	if len(ca) > 0 && !roots.AppendCertsFromPEM(ca) {
		return nil, errors.New("invalid HIS CA certificate")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots}
	return &Client{http: &http.Client{Timeout: 15 * time.Second, Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

func safeTransportError(err error) error {
	var cert *tls.CertificateVerificationError
	if errors.As(err, &cert) {
		return integration.ErrCertificate
	}
	var timeout net.Error
	if errors.As(err, &timeout) && timeout.Timeout() {
		return integration.ErrTimeout
	}
	if errors.Is(err, context.Canceled) {
		return integration.ErrCancelled
	}
	var dns *net.DNSError
	if errors.As(err, &dns) {
		return integration.ErrDNS
	}
	return integration.ErrUnavailable
}

func (c *Client) request(ctx context.Context, origin integration.Origin, path, bearer string, body any, fhir bool, target any) (resultErr error) {
	// Technical token/refresh/probe exchanges are deliberately never captured.
	var span fhirlog.Span
	if fhir {
		span = c.journal.Begin()
	}
	exchange := fhirlog.Exchange{Method: http.MethodGet, URL: origin.String() + path, Accept: "application/fhir+json"}
	defer func() {
		if resultErr != nil {
			var failure integration.ConnectionError
			if errors.As(resultErr, &failure) {
				exchange.Failure = failure.Error()
			} else {
				exchange.Failure = "Не удалось выполнить запрос"
			}
		}
		c.journal.Record(span, exchange, bearer)
	}()

	var data []byte
	var err error
	method := http.MethodGet
	if body != nil {
		data, err = json.Marshal(body)
		if err != nil {
			return integration.ErrProtocol
		}
		if len(data) > 64<<10 {
			return integration.ErrProtocol
		}
		method = http.MethodPost
	}
	req, err := http.NewRequestWithContext(ctx, method, origin.String()+path, bytes.NewReader(data))
	if err != nil {
		return integration.ErrInvalidOrigin
	}
	accept := "application/json"
	if fhir {
		accept = "application/fhir+json"
	}
	req.Header.Set("Accept", accept)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	// No GetBody means even a redirect/retry-capable transport cannot replay credentials.
	req.GetBody = nil
	exchange.Authenticated = bearer != ""
	exchange.Sent = true
	response, err := c.http.Do(req)
	if err != nil {
		return safeTransportError(err)
	}
	defer response.Body.Close()
	exchange.Status = response.StatusCode
	exchange.ResponseContentType = response.Header.Get("Content-Type")
	exchange.Location = response.Header.Get("Location")
	raw, err := io.ReadAll(io.LimitReader(response.Body, (4<<20)+1))
	exchange.ResponseBody = raw
	if err != nil {
		return integration.ErrUnavailable
	}
	if len(raw) > 4<<20 {
		return integration.ErrProtocol
	}
	if response.StatusCode != http.StatusOK {
		// Deliberately do not echo remote diagnostics: they can reflect credentials.
		switch response.StatusCode {
		case 401:
			if path == "/api/service-auth/token" {
				return integration.ErrKeyRejected
			}
			return integration.ErrSessionRejected
		case 403:
			return integration.ErrAccessDenied
		case 404:
			return integration.ErrEndpoint
		case 429:
			return integration.ErrRateLimited
		default:
			if response.StatusCode >= 300 && response.StatusCode < 400 {
				return integration.ErrRedirect
			}
			if response.StatusCode >= 500 {
				return integration.ErrRemoteFailure
			}
			return integration.ErrProtocol
		}
	}
	contentType := strings.ToLower(strings.TrimSpace(strings.Split(response.Header.Get("Content-Type"), ";")[0]))
	if contentType != accept {
		return integration.ErrProtocol
	}
	if err = json.Unmarshal(raw, target); err != nil {
		return integration.ErrProtocol
	}
	return nil
}

func (c *Client) Token(ctx context.Context, origin integration.Origin, key string) (integration.Tokens, error) {
	var t integration.Tokens
	err := c.request(ctx, origin, "/api/service-auth/token", "", struct {
		Key string `json:"apiKey"`
	}{key}, false, &t)
	return t, err
}
func (c *Client) Refresh(ctx context.Context, origin integration.Origin, refresh string) (integration.Tokens, error) {
	var t integration.Tokens
	err := c.request(ctx, origin, "/api/service-auth/refresh", "", struct {
		Refresh string `json:"refreshToken"`
	}{refresh}, false, &t)
	return t, err
}
func (c *Client) Probe(ctx context.Context, origin integration.Origin, bearer string) error {
	var status struct {
		Status  string `json:"status"`
		ID      string `json:"serviceAccountId"`
		Role    string `json:"role"`
		Version string `json:"fhirVersion"`
	}
	if err := c.request(ctx, origin, "/api/testConnection", bearer, nil, false, &status); err != nil {
		return err
	}
	if status.Status != "connected" || status.ID == "" || status.Role != "LIS" || status.Version != "5.0.0" {
		return integration.ErrIncompatible
	}
	var metadata struct {
		Type    string `json:"resourceType"`
		Version string `json:"fhirVersion"`
	}
	if err := c.request(ctx, origin, "/fhir/metadata", bearer, nil, true, &metadata); err != nil {
		return err
	}
	if metadata.Type != "CapabilityStatement" || metadata.Version != "5.0.0" {
		return integration.ErrIncompatible
	}
	return nil
}
