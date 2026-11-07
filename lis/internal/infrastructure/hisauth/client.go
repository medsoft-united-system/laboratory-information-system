// Package hisauth implements the C2 technical JSON API and metadata probe.
package hisauth

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"laboratory-information-system/lis/internal/integration"
)

type Client struct{ http *http.Client }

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
		return errors.New("Сертификат HIS не прошёл проверку CA или hostname")
	}
	var timeout net.Error
	if errors.As(err, &timeout) && timeout.Timeout() {
		return errors.New("HIS не ответила вовремя; исход запроса неизвестен, требуется переподключение")
	}
	if errors.Is(err, context.Canceled) {
		return errors.New("Запрос к HIS отменён")
	}
	return errors.New("Не удалось связаться с HIS")
}

func (c *Client) request(ctx context.Context, origin integration.Origin, path, bearer string, body any, fhir bool, target any) error {
	var data []byte
	var err error
	method := http.MethodGet
	if body != nil {
		data, err = json.Marshal(body)
		if err != nil {
			return errors.New("Не удалось сформировать запрос")
		}
		if len(data) > 64<<10 {
			return errors.New("Слишком большой запрос к HIS")
		}
		method = http.MethodPost
	}
	req, err := http.NewRequestWithContext(ctx, method, origin.String()+path, bytes.NewReader(data))
	if err != nil {
		return errors.New("Некорректный адрес HIS")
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
	response, err := c.http.Do(req)
	if err != nil {
		return safeTransportError(err)
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, (4<<20)+1))
	if err != nil {
		return errors.New("Не удалось прочитать ответ HIS")
	}
	if len(raw) > 4<<20 {
		return errors.New("Ответ HIS превышает 4 MiB")
	}
	if response.StatusCode != http.StatusOK {
		// Deliberately do not echo remote diagnostics: they can reflect credentials.
		switch response.StatusCode {
		case 401:
			return errors.New("HIS отклонила ключ или сервисную сессию (401)")
		case 403:
			return errors.New("Сервисному аккаунту запрещён доступ (403)")
		case 429:
			return errors.New("HIS ограничила частоту запросов (429)")
		default:
			return fmt.Errorf("HIS вернула HTTP %d", response.StatusCode)
		}
	}
	contentType := strings.ToLower(strings.TrimSpace(strings.Split(response.Header.Get("Content-Type"), ";")[0]))
	if contentType != accept {
		return errors.New("HIS вернула неожиданный Content-Type")
	}
	if err = json.Unmarshal(raw, target); err != nil {
		return errors.New("HIS вернула некорректный JSON")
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
		return errors.New("HIS не подтвердила сервисное подключение FHIR R5")
	}
	var metadata struct {
		Type    string `json:"resourceType"`
		Version string `json:"fhirVersion"`
	}
	if err := c.request(ctx, origin, "/fhir/metadata", bearer, nil, true, &metadata); err != nil {
		return err
	}
	if metadata.Type != "CapabilityStatement" || metadata.Version != "5.0.0" {
		return errors.New("HIS не поддерживает согласованный FHIR R5 5.0.0")
	}
	return nil
}
