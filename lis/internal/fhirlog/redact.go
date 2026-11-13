package fhirlog

import (
	"bytes"
	"encoding/json"
	"io"
	"mime"
	"net/url"
	"regexp"
	"strings"
)

const hidden = "[скрыто]"

var credentialPattern = regexp.MustCompile(`(?i)msa_[0-9a-f]{32}\.[a-z0-9_-]{43}|Bearer\s+[^\s"<>]+|eyJ[a-zA-Z0-9_-]+\.[a-zA-Z0-9_-]+\.[a-zA-Z0-9_-]+`)

func hideSecrets(value string, secrets []string) string {
	for _, secret := range secrets {
		if secret != "" {
			value = strings.ReplaceAll(value, secret, hidden)
		}
	}
	return credentialPattern.ReplaceAllString(value, hidden)
}

func mediaType(value string) string {
	if value == "" {
		return ""
	}
	media, _, err := mime.ParseMediaType(value)
	if err != nil {
		return "неизвестный тип"
	}
	switch media {
	case "application/fhir+json", "application/json", "application/problem+json", "text/html", "text/plain":
		return media
	default:
		return "не FHIR JSON"
	}
}

func sensitive(name string) bool {
	name = strings.ToLower(strings.NewReplacer("_", "", "-", "").Replace(name))
	switch name {
	case "authorization", "cookie", "setcookie", "apikey", "accesstoken", "refreshtoken", "password", "clientsecret", "secret", "token", "jwt", "diagnostics", "message":
		return true
	}
	return false
}

func safeURL(raw string, secrets []string) string {
	if raw == "" {
		return ""
	}
	if len(raw) > 8192 {
		return "[адрес превышает лимит журнала]"
	}
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "") || parsed.Fragment != "" {
		return "[адрес скрыт]"
	}
	parsed.User = nil
	parsed.RawPath = ""
	query, err := url.ParseQuery(parsed.RawQuery)
	if err != nil {
		return "[адрес скрыт]"
	}
	for key, values := range query {
		switch key {
		case "status", "_count", "based-on", "_cursor":
			for i := range values {
				values[i] = hideSecrets(values[i], secrets)
			}
			query[key] = values
		default:
			query[key] = []string{hidden}
		}
	}
	parsed.RawQuery = query.Encode()
	return hideSecrets(parsed.String(), secrets)
}

func safeBody(raw []byte, contentType string, secrets []string) Body {
	result := Body{Bytes: len(raw)}
	if len(raw) == 0 {
		return result
	}
	if len(raw) > MaxBodyBytes {
		result.Note = "Тело превышает 64 КиБ и не сохранено в журнале."
		return result
	}
	if mediaType(contentType) != "application/fhir+json" {
		result.Note = "Тело не показано: ответ не имеет формата FHIR JSON."
		return result
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var document map[string]any
	if decoder.Decode(&document) != nil || document == nil {
		result.Note = "Тело не показано: некорректный FHIR JSON."
		return result
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		result.Note = "Тело не показано: некорректный FHIR JSON."
		return result
	}
	switch document["resourceType"] {
	case "Patient", "Practitioner", "ServiceRequest", "Observation", "Bundle", "CapabilityStatement", "OperationOutcome":
	default:
		result.Note = "Тело не показано: неизвестный тип FHIR-ресурса."
		return result
	}
	clean := scrub(document, secrets, 0, false)
	formatted, err := json.MarshalIndent(clean, "", "  ")
	if err != nil || len(formatted) > MaxBodyBytes {
		result.Note = "Отформатированное тело превышает лимит журнала."
		return result
	}
	result.Text = string(formatted)
	return result
}

func scrub(value any, secrets []string, depth int, outcome bool) any {
	if depth > 32 {
		return hidden
	}
	switch current := value.(type) {
	case map[string]any:
		if current["resourceType"] == "OperationOutcome" {
			outcome = true
		}
		result := make(map[string]any, len(current))
		for key, item := range current {
			cleanKey := hideSecrets(key, secrets)
			if sensitive(key) || (outcome && (key == "text" || key == "div")) {
				result[cleanKey] = hidden
				continue
			}
			result[cleanKey] = scrub(item, secrets, depth+1, outcome)
		}
		return result
	case []any:
		result := make([]any, len(current))
		for i, item := range current {
			result[i] = scrub(item, secrets, depth+1, outcome)
		}
		return result
	case string:
		return hideSecrets(current, secrets)
	default:
		return value
	}
}
