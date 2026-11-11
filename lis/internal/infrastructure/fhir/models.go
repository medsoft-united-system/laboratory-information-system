// Package fhir implements only the agreed C2 subset of FHIR R5, not a general SDK.
package fhir

import "encoding/json"

type ResourceType string

const (
	PatientType        ResourceType = "Patient"
	PractitionerType   ResourceType = "Practitioner"
	ServiceRequestType ResourceType = "ServiceRequest"
	ObservationType    ResourceType = "Observation"
)

// Document preserves the exact received JSON, including informational fields
// outside our typed subset. Callers must not rewrite JSON from Value for history.
type Document[T any] struct {
	Value T
	JSON  json.RawMessage
}

type Reference struct {
	Reference string `json:"reference"`
}
type Coding struct {
	System  string `json:"system"`
	Code    string `json:"code"`
	Display string `json:"display,omitempty"`
}
type CodeableConcept struct {
	Coding []Coding `json:"coding"`
}
type CodeableReference struct {
	Concept *CodeableConcept `json:"concept"`
}
type Annotation struct {
	Text string `json:"text"`
}
type HumanName struct {
	Use    string   `json:"use"`
	Family string   `json:"family"`
	Given  []string `json:"given"`
}
type Patient struct {
	ResourceType ResourceType `json:"resourceType"`
	ID           string       `json:"id"`
	Active       *bool        `json:"active"`
	Name         []HumanName  `json:"name"`
	Gender       string       `json:"gender"`
	BirthDate    string       `json:"birthDate"`
}
type Practitioner struct {
	ResourceType ResourceType `json:"resourceType"`
	ID           string       `json:"id"`
	Active       *bool        `json:"active"`
	Name         []HumanName  `json:"name"`
}
type ServiceRequest struct {
	ResourceType ResourceType      `json:"resourceType"`
	ID           string            `json:"id"`
	Status       string            `json:"status"`
	Intent       string            `json:"intent"`
	Code         CodeableReference `json:"code"`
	Subject      Reference         `json:"subject"`
	Requester    Reference         `json:"requester"`
	AuthoredOn   string            `json:"authoredOn"`
	Note         []Annotation      `json:"note,omitempty"`
}
type Observation struct {
	ResourceType ResourceType    `json:"resourceType"`
	ID           string          `json:"id,omitempty"`
	Status       string          `json:"status"`
	Code         CodeableConcept `json:"code"`
	Subject      Reference       `json:"subject"`
	BasedOn      []Reference     `json:"basedOn"`
	Issued       string          `json:"issued"`
	ValueString  *string         `json:"valueString"`
}
type Link struct {
	Relation string `json:"relation"`
	URL      string `json:"url"`
}
type BundleEntry struct {
	FullURL  string          `json:"fullUrl"`
	Resource json.RawMessage `json:"resource"`
	Search   struct {
		Mode string `json:"mode"`
	} `json:"search"`
}
type Bundle struct {
	ResourceType string        `json:"resourceType"`
	Type         string        `json:"type"`
	Total        *int          `json:"total,omitempty"`
	Link         []Link        `json:"link"`
	Entry        []BundleEntry `json:"entry,omitempty"`
}
type CapabilityStatement struct {
	ResourceType string   `json:"resourceType"`
	FHIRVersion  string   `json:"fhirVersion"`
	Format       []string `json:"format,omitempty"`
}
type OutcomeIssue struct {
	Severity    string          `json:"severity"`
	Code        string          `json:"code"`
	Details     CodeableConcept `json:"details"`
	Diagnostics string          `json:"diagnostics,omitempty"`
}
type OperationOutcome struct {
	ResourceType string         `json:"resourceType"`
	Issue        []OutcomeIssue `json:"issue"`
}

type Page[T any] struct {
	Entries []Document[T]
	Next    string
	Total   *int
}

type identified interface{ resourceID() string }

func (v Patient) resourceID() string        { return v.ID }
func (v Practitioner) resourceID() string   { return v.ID }
func (v ServiceRequest) resourceID() string { return v.ID }
func (v Observation) resourceID() string    { return v.ID }

func (c *CodeableReference) UnmarshalJSON(data []byte) error {
	var value struct {
		Concept   *CodeableConcept `json:"concept"`
		Coding    json.RawMessage  `json:"coding"`
		Reference json.RawMessage  `json:"reference"`
	}
	if json.Unmarshal(data, &value) != nil || len(value.Coding) > 0 || len(value.Reference) > 0 {
		return invalid()
	}
	c.Concept = value.Concept
	return nil
}
