package fhir

import "laboratory-information-system/lis/internal/fhirlog"

// WithJournal returns a configured client without mutating an in-use instance.
func (c *Client) WithJournal(journal *fhirlog.Journal) *Client {
	return &Client{http: c.http, tokens: c.tokens, journal: journal}
}
