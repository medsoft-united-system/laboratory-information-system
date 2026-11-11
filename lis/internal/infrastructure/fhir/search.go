package fhir

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"laboratory-information-system/lis/internal/integration"
)

func searchCount(count int) bool { return count >= 1 && count <= 100 }
func validStatus(status string) bool {
	return status == "" || status == "active" || status == "completed"
}

func (c *Client) search(ctx context.Context, snapshot integration.Snapshot, kind string, query url.Values, next string) (Bundle, error) {
	path := "/fhir/" + kind
	link := path + "?" + query.Encode()
	if next != "" {
		link = next
	}
	target, err := safeURL(snapshot, path, link, true)
	if err != nil {
		return Bundle{}, err
	}
	data, _, err := c.request(ctx, snapshot, http.MethodGet, target, nil, http.StatusOK)
	if err != nil {
		return Bundle{}, err
	}
	var bundle Bundle
	if decode(data, &bundle) != nil || bundle.ResourceType != "Bundle" || bundle.Type != "searchset" || (bundle.Total != nil && *bundle.Total < 0) {
		return Bundle{}, invalid()
	}
	selfCount, nextCount := 0, 0
	for _, link := range bundle.Link {
		if link.Relation != "self" && link.Relation != "next" {
			continue
		}
		if link.URL == "" {
			return Bundle{}, invalid()
		}
		if _, err = safeURL(snapshot, path, link.URL, true); err != nil {
			return Bundle{}, err
		}
		if link.Relation == "self" {
			selfCount++
		} else {
			nextCount++
		}
	}
	if selfCount != 1 || nextCount > 1 {
		return Bundle{}, invalid()
	}
	return bundle, nil
}

func parsePage[T identified](snapshot integration.Snapshot, kind string, bundle Bundle) (Page[T], error) {
	result := Page[T]{Total: bundle.Total, Entries: make([]Document[T], 0, len(bundle.Entry))}
	for _, link := range bundle.Link {
		if link.Relation == "next" {
			result.Next = link.URL
		}
	}
	seen := make(map[string]bool)
	for _, entry := range bundle.Entry {
		if entry.Search.Mode != "match" || entry.FullURL == "" {
			return Page[T]{}, invalid()
		}
		resource, err := document[T](entry.Resource)
		if err != nil {
			return Page[T]{}, err
		}
		resourceID := resource.Value.resourceID()
		if _, err = safeURL(snapshot, "/fhir/"+kind+"/"+resourceID, entry.FullURL, false); err != nil {
			return Page[T]{}, err
		}
		id := strings.ToLower(resourceID)
		if seen[id] {
			return Page[T]{}, invalid()
		}
		seen[id] = true
		result.Entries = append(result.Entries, resource)
	}
	return result, nil
}

// ServiceRequestsPage supports manual UI paging. next is opaque and must come
// from HIS. Call SearchServiceRequests for a complete bounded traversal.
func (c *Client) ServiceRequestsPage(ctx context.Context, snapshot integration.Snapshot, status string, count int, next string) (Page[ServiceRequest], error) {
	if !validStatus(status) || !searchCount(count) {
		return Page[ServiceRequest]{}, badInput()
	}
	query := serviceQuery(status, count)
	bundle, err := c.search(ctx, snapshot, "ServiceRequest", query, next)
	if err != nil {
		return Page[ServiceRequest]{}, err
	}
	page, err := parsePage[ServiceRequest](snapshot, "ServiceRequest", bundle)
	if err != nil {
		return Page[ServiceRequest]{}, err
	}
	for _, resource := range page.Entries {
		if status != "" && resource.Value.Status != status {
			return Page[ServiceRequest]{}, invalid()
		}
	}
	return page, nil
}

func serviceQuery(status string, count int) url.Values {
	q := url.Values{"_count": {strconv.Itoa(count)}}
	if status != "" {
		q.Set("status", status)
	}
	return q
}

type traversal struct {
	initial string
	pages   int
	bytes   int
	links   map[string]bool
	ids     map[string]bool
}

func newTraversal(initial string) *traversal {
	return &traversal{initial: initial, links: make(map[string]bool), ids: make(map[string]bool)}
}
func (t *traversal) visit(snapshot integration.Snapshot, kind, link string) error {
	if t.pages >= 1000 {
		return &Error{Kind: "protocol", Code: "search_limit_exceeded"}
	}
	t.pages++
	if link == "" {
		link = t.initial
	}
	target, err := safeURL(snapshot, "/fhir/"+kind, link, true)
	if err != nil {
		return err
	}
	// All accepted authorities are the same origin; use the configured spelling
	// for loop detection so :443/omitted-port aliases cannot repeat a page.
	base, _ := url.Parse(snapshot.Origin.String())
	target.Host = base.Host
	target.RawQuery = target.Query().Encode()
	key := target.String()
	if t.links[key] {
		return &Error{Kind: "protocol", Code: "pagination_cycle"}
	}
	t.links[key] = true
	return nil
}
func (t *traversal) add(id string, raw []byte) error {
	id = strings.ToLower(id)
	if t.ids[id] {
		return &Error{Kind: "protocol", Code: "duplicate_resource"}
	}
	t.ids[id] = true
	t.bytes += len(raw)
	if t.bytes > 64<<20 {
		return &Error{Kind: "protocol", Code: "search_limit_exceeded"}
	}
	return nil
}

// SearchServiceRequests follows every page. Safety bounds cause an explicit
// error, never a successful truncated queue. Use ServiceRequestsPage for large UI lists.
func (c *Client) SearchServiceRequests(ctx context.Context, snapshot integration.Snapshot, status string, count int) ([]Document[ServiceRequest], error) {
	result := make([]Document[ServiceRequest], 0)
	walk := newTraversal("/fhir/ServiceRequest?" + serviceQuery(status, count).Encode())
	next := ""
	for {
		if err := walk.visit(snapshot, "ServiceRequest", next); err != nil {
			return nil, err
		}
		page, err := c.ServiceRequestsPage(ctx, snapshot, status, count, next)
		if err != nil {
			return nil, err
		}
		for _, resource := range page.Entries {
			if err = walk.add(resource.Value.ID, resource.JSON); err != nil {
				return nil, err
			}
			result = append(result, resource)
		}
		if page.Next == "" {
			return result, nil
		}
		next = page.Next
	}
}

// FindObservationByServiceRequest accepts the validated order so a result for a
// different patient or LOINC cannot be mistaken for this order's result.
func (c *Client) FindObservationByServiceRequest(ctx context.Context, snapshot integration.Snapshot, order ServiceRequest) (*Document[Observation], error) {
	if validateOrder(order) != nil {
		return nil, badInput()
	}
	query := url.Values{"based-on": {"ServiceRequest/" + order.ID}, "_count": {"20"}}
	walk := newTraversal("/fhir/Observation?" + query.Encode())
	next := ""
	var found *Document[Observation]
	for {
		if err := walk.visit(snapshot, "Observation", next); err != nil {
			return nil, err
		}
		bundle, err := c.search(ctx, snapshot, "Observation", query, next)
		if err != nil {
			return nil, err
		}
		page, err := parsePage[Observation](snapshot, "Observation", bundle)
		if err != nil {
			return nil, err
		}
		for _, resource := range page.Entries {
			if !matchesOrder(order, resource.Value) || found != nil {
				return nil, invalid()
			}
			if err = walk.add(resource.Value.ID, resource.JSON); err != nil {
				return nil, err
			}
			copy := resource
			found = &copy
		}
		if page.Next == "" {
			return found, nil
		}
		next = page.Next
	}
}
