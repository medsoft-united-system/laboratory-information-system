package fhir

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"laboratory-information-system/lis/internal/integration"
)

func (c *Client) CreateObservation(ctx context.Context, snapshot integration.Snapshot, order ServiceRequest, input Observation) (Document[Observation], error) {
	raw, err := json.Marshal(input)
	if err != nil || validateOrder(order) != nil || order.Status != "active" || validateObservation(raw, input, false) != nil || !matchesOrder(order, input) {
		return Document[Observation]{}, badInput()
	}
	value := strings.TrimSpace(*input.ValueString)
	input.ValueString = &value
	raw, err = json.Marshal(input)
	if err != nil {
		return Document[Observation]{}, badInput()
	}
	target, err := safeURL(snapshot, "/fhir/Observation", "/fhir/Observation", false)
	if err != nil {
		return Document[Observation]{}, err
	}
	data, headers, err := c.request(ctx, snapshot, http.MethodPost, target, raw, http.StatusCreated)
	if err != nil {
		return Document[Observation]{}, err
	}
	result, err := document[Observation](data)
	if err != nil {
		return Document[Observation]{}, invalidCreateResponse()
	}
	location := headers.Get("Location")
	if location == "" {
		return Document[Observation]{}, invalidCreateResponse()
	}
	if _, err = safeURLAt(snapshot, "/fhir/Observation/"+result.Value.ID, location, false, "/fhir/Observation"); err != nil {
		return Document[Observation]{}, invalidCreateResponse()
	}
	issued, _ := time.Parse(time.RFC3339, input.Issued)
	received, _ := time.Parse(time.RFC3339, result.Value.Issued)
	if !matchesOrder(order, result.Value) || *result.Value.ValueString != value || !issued.Equal(received) {
		return Document[Observation]{}, invalidCreateResponse()
	}
	return result, nil
}
func invalidCreateResponse() *Error {
	return &Error{Kind: "protocol", HTTPStatus: 201, Code: "invalid_created_observation", UnknownOutcome: true}
}
