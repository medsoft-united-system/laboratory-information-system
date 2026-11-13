// Package fhirlog keeps a bounded, opt-in diagnostic journal in process memory.
// It is not a medical archive, delivery queue or persistent application log.
package fhirlog

import (
	"sync"
	"time"
)

const MaxEntries = 100
const MaxBodyBytes = 64 << 10

// Exchange contains only the fields needed for demonstration. There is no
// arbitrary header map: cookies and Authorization values cannot be retained.
type Exchange struct {
	EndpointID, Method, URL                string
	Accept, RequestContentType, Prefer     string
	Authenticated, Sent                    bool
	RequestBody, ResponseBody              []byte
	Status                                 int
	ResponseContentType, Location, Failure string
	UnknownOutcome                         bool
}

type Body struct {
	Text, Note string
	Bytes      int
}

type Entry struct {
	ID                                     uint64
	StartedAt                              time.Time
	DurationMS                             int64
	EndpointID, Method, URL                string
	Accept, RequestContentType, Prefer     string
	Authenticated, Sent                    bool
	RequestBody, ResponseBody              Body
	Status                                 int
	ResponseContentType, Location, Failure string
	UnknownOutcome                         bool
}

type View struct {
	Enabled bool
	Entries []Entry
	Dropped uint64
}

type Span struct {
	generation uint64
	started    time.Time
}

type Journal struct {
	mu                        sync.Mutex
	enabled                   bool
	generation, next, dropped uint64
	entries                   []Entry
}

func New(enabled bool) *Journal { return &Journal{enabled: enabled, generation: 1} }

func (j *Journal) Begin() Span {
	if j == nil {
		return Span{}
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if !j.enabled {
		return Span{}
	}
	return Span{generation: j.generation, started: time.Now()}
}

func (j *Journal) Record(span Span, exchange Exchange, secrets ...string) {
	if j == nil || span.generation == 0 {
		return
	}
	j.mu.Lock()
	valid := j.enabled && span.generation == j.generation
	j.mu.Unlock()
	if !valid {
		return
	}
	entry := Entry{
		StartedAt: span.started.UTC(), DurationMS: time.Since(span.started).Milliseconds(),
		EndpointID: exchange.EndpointID, Method: exchange.Method, URL: safeURL(exchange.URL, secrets),
		Accept: mediaType(exchange.Accept), RequestContentType: mediaType(exchange.RequestContentType), Prefer: exchange.Prefer,
		Authenticated: exchange.Authenticated, Sent: exchange.Sent,
		RequestBody:  safeBody(exchange.RequestBody, exchange.RequestContentType, secrets),
		ResponseBody: safeBody(exchange.ResponseBody, exchange.ResponseContentType, secrets),
		Status:       exchange.Status, ResponseContentType: mediaType(exchange.ResponseContentType),
		Location: safeURL(exchange.Location, secrets), Failure: hideSecrets(exchange.Failure, secrets), UnknownOutcome: exchange.UnknownOutcome,
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	// Clear/stop may have happened while bodies were being sanitised.
	if !j.enabled || span.generation != j.generation {
		return
	}
	j.next++
	entry.ID = j.next
	if len(j.entries) == MaxEntries {
		copy(j.entries, j.entries[1:])
		j.entries[len(j.entries)-1] = entry
		j.dropped++
	} else {
		j.entries = append(j.entries, entry)
	}
}

func (j *Journal) Snapshot() View {
	j.mu.Lock()
	defer j.mu.Unlock()
	view := View{Enabled: j.enabled, Dropped: j.dropped, Entries: make([]Entry, len(j.entries))}
	for i := range j.entries {
		view.Entries[len(j.entries)-1-i] = j.entries[i]
	}
	return view
}

func (j *Journal) Start() {
	j.mu.Lock()
	defer j.mu.Unlock()
	if !j.enabled {
		j.enabled = true
		j.generation++
	}
}
func (j *Journal) Stop() {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.enabled = false
	j.generation++
}
func (j *Journal) Clear() {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.entries = nil
	j.dropped = 0
	j.generation++
}
