package fhir

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"laboratory-information-system/lis/internal/integration"
)

func document[T identified](data []byte) (Document[T], error) {
	var value T
	if err := decode(data, &value); err != nil {
		return Document[T]{}, err
	}
	if err := validateTyped(value, data); err != nil {
		return Document[T]{}, err
	}
	return Document[T]{Value: value, JSON: append(json.RawMessage(nil), data...)}, nil
}

func readDocument[T identified](c *Client, ctx context.Context, snapshot integration.Snapshot, kind, id string) (Document[T], error) {
	if !validID(id) {
		return Document[T]{}, badInput()
	}
	path := "/fhir/" + kind + "/" + strings.ToLower(id)
	target, err := safeURL(snapshot, path, path, false)
	if err != nil {
		return Document[T]{}, err
	}
	data, _, err := c.request(ctx, snapshot, http.MethodGet, target, nil, http.StatusOK)
	if err != nil {
		return Document[T]{}, err
	}
	result, err := document[T](data)
	if err != nil {
		return Document[T]{}, err
	}
	if !strings.EqualFold(result.Value.resourceID(), id) {
		return Document[T]{}, invalid()
	}
	return result, nil
}
func (c *Client) GetPatient(ctx context.Context, snapshot integration.Snapshot, id string) (Document[Patient], error) {
	return readDocument[Patient](c, ctx, snapshot, "Patient", id)
}
func (c *Client) GetPractitioner(ctx context.Context, snapshot integration.Snapshot, id string) (Document[Practitioner], error) {
	return readDocument[Practitioner](c, ctx, snapshot, "Practitioner", id)
}
func (c *Client) GetServiceRequest(ctx context.Context, snapshot integration.Snapshot, id string) (Document[ServiceRequest], error) {
	return readDocument[ServiceRequest](c, ctx, snapshot, "ServiceRequest", id)
}
func (c *Client) GetObservation(ctx context.Context, snapshot integration.Snapshot, id string) (Document[Observation], error) {
	return readDocument[Observation](c, ctx, snapshot, "Observation", id)
}
func (c *Client) GetMetadata(ctx context.Context, snapshot integration.Snapshot) (Document[CapabilityStatement], error) {
	target, err := safeURL(snapshot, "/fhir/metadata", "/fhir/metadata", false)
	if err != nil {
		return Document[CapabilityStatement]{}, err
	}
	data, _, err := c.request(ctx, snapshot, http.MethodGet, target, nil, http.StatusOK)
	if err != nil {
		return Document[CapabilityStatement]{}, err
	}
	var value CapabilityStatement
	if decode(data, &value) != nil || value.ResourceType != "CapabilityStatement" || value.FHIRVersion != "5.0.0" {
		return Document[CapabilityStatement]{}, invalid()
	}
	return Document[CapabilityStatement]{Value: value, JSON: append(json.RawMessage(nil), data...)}, nil
}

// Decode validates a C2 resource snapshot without making an HTTP request.
func Decode[T identified](data []byte) (Document[T], error) { return document[T](data) }
