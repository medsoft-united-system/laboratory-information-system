package hisauth

import "laboratory-information-system/lis/internal/fhirlog"

// WithJournal captures only FHIR metadata, never the technical credential API.
func (c *Client) WithJournal(journal *fhirlog.Journal) *Client {
	return &Client{http: c.http, journal: journal}
}
