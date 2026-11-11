package fhir

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

func validID(id string) bool {
	if len(id) != 36 || id[8] != '-' || id[13] != '-' || id[18] != '-' || id[23] != '-' {
		return false
	}
	compact := strings.ReplaceAll(id, "-", "")
	if len(compact) != 32 {
		return false
	}
	_, err := hex.DecodeString(compact)
	return err == nil
}
func referenceID(reference, kind string) (string, error) {
	prefix := kind + "/"
	if !strings.HasPrefix(reference, prefix) {
		return "", invalid()
	}
	id := strings.TrimPrefix(reference, prefix)
	if !validID(id) {
		return "", invalid()
	}
	return id, nil
}
func validTime(value string) bool {
	// Go's RFC3339 parser also accepts comma fractions; C2 deliberately does not.
	if len(value) < 20 || value[10] != 'T' || value[13] != ':' || value[16] != ':' {
		return false
	}
	end := 19
	if value[end] == '.' {
		start := end + 1
		end = start
		for end < len(value) && value[end] >= '0' && value[end] <= '9' {
			end++
		}
		if end-start < 1 || end-start > 3 {
			return false
		}
	}
	zone := value[end:]
	if zone != "Z" && (len(zone) != 6 || (zone[0] != '+' && zone[0] != '-') || zone[3] != ':') {
		return false
	}
	if zone != "Z" {
		hours, e1 := strconv.Atoi(zone[1:3])
		minutes, e2 := strconv.Atoi(zone[4:])
		if e1 != nil || e2 != nil || hours > 23 || minutes > 59 {
			return false
		}
	}
	_, err := time.Parse(time.RFC3339, value)
	return err == nil
}
func validCode(code CodeableConcept) bool {
	if len(code.Coding) != 1 {
		return false
	}
	c := code.Coding[0]
	if c.System != "http://loinc.org" || strings.TrimSpace(c.Display) == "" {
		return false
	}
	dash := strings.LastIndex(c.Code, "-")
	if dash < 1 || dash != len(c.Code)-2 {
		return false
	}
	for i, ch := range c.Code {
		if i == dash {
			continue
		}
		if ch < '0' || ch > '9' {
			return false
		}
	}
	return true
}
func validName(names []HumanName) bool {
	if len(names) == 0 {
		return false
	}
	n := names[0]
	if n.Use != "official" || strings.TrimSpace(n.Family) == "" || len(n.Given) == 0 {
		return false
	}
	for _, part := range n.Given {
		if strings.TrimSpace(part) == "" {
			return false
		}
	}
	return true
}
func validValue(value *string) bool {
	if value == nil || !utf8.ValidString(*value) {
		return false
	}
	length := utf8.RuneCountInString(strings.TrimSpace(*value))
	return length >= 1 && length <= 2000
}

// Reject case aliases because encoding/json matches struct fields without case
// sensitivity. Unknown informational fields remain allowed and are preserved.
func decode(data []byte, target any) error {
	if !utf8.Valid(data) {
		return invalid()
	}
	known := make(map[string]string)
	for _, name := range strings.Fields("resourceType id status intent code concept coding system display subject requester reference authoredOn note text name use family given active birthDate gender basedOn issued valueString type total entry resource link relation url fullUrl search mode fhirVersion issue severity details diagnostics modifierExtension component hasMember dataAbsentReason") {
		known[strings.ToLower(name)] = name
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if !validTokens(decoder, known, 0) {
		return invalid()
	}
	if _, err := decoder.Token(); err != io.EOF {
		return invalid()
	}
	if err := json.Unmarshal(data, target); err != nil {
		return invalid()
	}
	return nil
}

func validTokens(decoder *json.Decoder, known map[string]string, depth int) bool {
	if depth > 64 {
		return false
	}
	token, err := decoder.Token()
	if err != nil {
		return false
	}
	delimiter, ok := token.(json.Delim)
	if !ok {
		return true
	}
	switch delimiter {
	case '{':
		seen := make(map[string]bool)
		for decoder.More() {
			keyToken, err := decoder.Token()
			if err != nil {
				return false
			}
			key, ok := keyToken.(string)
			if !ok || seen[key] {
				return false
			}
			seen[key] = true
			if exact, ok := known[strings.ToLower(key)]; ok && exact != key {
				return false
			}
			if !validTokens(decoder, known, depth+1) {
				return false
			}
		}
		closing, err := decoder.Token()
		return err == nil && closing == json.Delim('}')
	case '[':
		for decoder.More() {
			if !validTokens(decoder, known, depth+1) {
				return false
			}
		}
		closing, err := decoder.Token()
		return err == nil && closing == json.Delim(']')
	default:
		return false
	}
}

func validateTyped(value any, data []byte) error {
	switch resource := value.(type) {
	case Patient:
		if resource.ResourceType != PatientType || !validID(resource.ID) {
			return invalid()
		}
		return validatePatient(resource)
	case Practitioner:
		if resource.ResourceType != PractitionerType || !validID(resource.ID) || resource.Active == nil || !validName(resource.Name) {
			return invalid()
		}
		return nil
	case ServiceRequest:
		return validateOrder(resource)
	case Observation:
		return validateObservation(data, resource, true)
	default:
		return invalid()
	}
}
func validatePatient(value Patient) error {
	if value.Active == nil || !validName(value.Name) {
		return invalid()
	}
	date, err := time.Parse("2006-01-02", value.BirthDate)
	if err != nil || date.Format("2006-01-02") != value.BirthDate {
		return invalid()
	}
	switch value.Gender {
	case "male", "female", "other", "unknown":
		return nil
	default:
		return invalid()
	}
}
func validateOrder(value ServiceRequest) error {
	if value.ResourceType != ServiceRequestType || !validID(value.ID) || (value.Status != "active" && value.Status != "completed") || value.Intent != "order" || value.Code.Concept == nil || !validCode(*value.Code.Concept) || !validTime(value.AuthoredOn) {
		return invalid()
	}
	if _, err := referenceID(value.Subject.Reference, "Patient"); err != nil {
		return err
	}
	if _, err := referenceID(value.Requester.Reference, "Practitioner"); err != nil {
		return err
	}
	if len(value.Note) > 1 {
		return invalid()
	}
	if len(value.Note) == 1 {
		n := utf8.RuneCountInString(strings.TrimSpace(value.Note[0].Text))
		if n < 1 || n > 2000 {
			return invalid()
		}
	}
	return nil
}
func validateObservation(data []byte, value Observation, withID bool) error {
	if value.ResourceType != ObservationType || value.Status != "final" || !validCode(value.Code) || len(value.BasedOn) != 1 || !validTime(value.Issued) || !validValue(value.ValueString) {
		return invalid()
	}
	if withID && !validID(value.ID) {
		return invalid()
	}
	if !withID && value.ID != "" {
		return invalid()
	}
	if _, err := referenceID(value.Subject.Reference, "Patient"); err != nil {
		return err
	}
	orderID, err := referenceID(value.BasedOn[0].Reference, "ServiceRequest")
	if err != nil {
		return err
	}
	if value.ID != "" && strings.EqualFold(value.ID, orderID) {
		return invalid()
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return invalid()
	}
	for key := range fields {
		if (strings.HasPrefix(key, "value") && key != "valueString") || key == "component" || key == "hasMember" || key == "dataAbsentReason" || key == "modifierExtension" {
			return invalid()
		}
	}
	return nil
}
