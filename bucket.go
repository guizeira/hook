package main

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"sort"
	"sync"
	"time"
)

const (
	bucketIDLen         = 8 // bytes → 16 hex chars
	maxRequestsPerBkt   = 100
	// 256 KiB covers typical webhook payloads (Stripe, GitHub, Shopify, …);
	// chosen so one bucket's full ring buffer ≈ 25 MiB and cannot on its own
	// blow the container's 128 MiB mem_limit via /to/<id> flooding.
	maxBodyBytes        = 256 << 10
	bucketTTL           = 7 * 24 * time.Hour
	janitorInterval     = 15 * time.Minute
	streamChannelBuffer = 16
)

// Request is one captured HTTP request to a bucket.
type Request struct {
	ID         string              `json:"id"`
	ReceivedAt time.Time           `json:"received_at"`
	Method     string              `json:"method"`
	Path       string              `json:"path"`
	Query      string              `json:"query"`
	RemoteIP   string              `json:"remote_ip"`
	Headers    map[string][]string `json:"headers"`
	Body       string              `json:"body"`
	BodySize   int                 `json:"body_size"`
	Truncated  bool                `json:"truncated"`
}

// Bucket holds up to maxRequestsPerBkt latest requests for one endpoint.
type Bucket struct {
	ID         string
	CreatedAt  time.Time
	LastActive time.Time

	mu       sync.Mutex
	requests []*Request                    // oldest → newest, ring-buffer behaviour via truncation
	seqSuffix uint64                        // per-bucket counter used to make request IDs unique
	subscribers map[chan *Request]struct{} // SSE subscribers
}

// Store is a bounded in-memory map of buckets.
type Store struct {
	mu      sync.RWMutex
	buckets map[string]*Bucket
}

func NewStore() *Store {
	return &Store{buckets: make(map[string]*Bucket)}
}

func newID(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

// Create allocates a new bucket with a random ID.
func (s *Store) Create() (*Bucket, error) {
	id, err := newID(bucketIDLen)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	b := &Bucket{
		ID:          id,
		CreatedAt:   now,
		LastActive:  now,
		subscribers: make(map[chan *Request]struct{}),
	}
	s.mu.Lock()
	s.buckets[id] = b
	s.mu.Unlock()
	return b, nil
}

func (s *Store) Get(id string) (*Bucket, bool) {
	s.mu.RLock()
	b, ok := s.buckets[id]
	s.mu.RUnlock()
	return b, ok
}

func (s *Store) Delete(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.buckets[id]
	if !ok {
		return false
	}
	b.closeAllSubscribers()
	delete(s.buckets, id)
	return true
}

// Count returns the current number of buckets. Used by status handler.
func (s *Store) Count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.buckets)
}

// Cleanup removes buckets idle longer than TTL. Returns how many it dropped.
func (s *Store) Cleanup(now time.Time) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	dropped := 0
	for id, b := range s.buckets {
		b.mu.Lock()
		stale := now.Sub(b.LastActive) > bucketTTL
		b.mu.Unlock()
		if stale {
			b.closeAllSubscribers()
			delete(s.buckets, id)
			dropped++
		}
	}
	return dropped
}

// --- Bucket methods ---

// Append adds a request, trimming to maxRequestsPerBkt, and fans out to subscribers.
func (b *Bucket) Append(r *http.Request, subpath string, body []byte, truncated bool, remoteIP string) *Request {
	b.mu.Lock()
	b.seqSuffix++
	b.mu.Unlock()

	reqID, _ := newID(4)

	req := &Request{
		ID:         reqID,
		ReceivedAt: time.Now().UTC(),
		Method:     r.Method,
		Path:       subpath,
		Query:      r.URL.RawQuery,
		RemoteIP:   remoteIP,
		Headers:    cloneHeaders(r.Header),
		Body:       string(body),
		BodySize:   len(body),
		Truncated:  truncated,
	}

	b.mu.Lock()
	b.requests = append(b.requests, req)
	if len(b.requests) > maxRequestsPerBkt {
		b.requests = b.requests[len(b.requests)-maxRequestsPerBkt:]
	}
	b.LastActive = time.Now().UTC()

	// Fan out to subscribers (non-blocking: drop event if their channel is full).
	for ch := range b.subscribers {
		select {
		case ch <- req:
		default:
		}
	}
	b.mu.Unlock()
	return req
}

// Snapshot returns a copy of current requests, newest first.
func (b *Bucket) Snapshot() []*Request {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]*Request, len(b.requests))
	copy(out, b.requests)
	sort.Slice(out, func(i, j int) bool {
		return out[i].ReceivedAt.After(out[j].ReceivedAt)
	})
	return out
}

// Clear drops all stored requests for this bucket.
func (b *Bucket) Clear() {
	b.mu.Lock()
	b.requests = nil
	b.LastActive = time.Now().UTC()
	b.mu.Unlock()
}

// Subscribe registers a channel to receive new requests. Call Unsubscribe when done.
func (b *Bucket) Subscribe() chan *Request {
	ch := make(chan *Request, streamChannelBuffer)
	b.mu.Lock()
	b.subscribers[ch] = struct{}{}
	b.mu.Unlock()
	return ch
}

func (b *Bucket) Unsubscribe(ch chan *Request) {
	b.mu.Lock()
	if _, ok := b.subscribers[ch]; ok {
		delete(b.subscribers, ch)
		close(ch)
	}
	b.mu.Unlock()
}

// closeAllSubscribers must be called with the Store's lock held when the bucket
// is being removed. It closes all SSE channels so active streams exit.
func (b *Bucket) closeAllSubscribers() {
	b.mu.Lock()
	for ch := range b.subscribers {
		delete(b.subscribers, ch)
		close(ch)
	}
	b.mu.Unlock()
}

func cloneHeaders(h http.Header) map[string][]string {
	out := make(map[string][]string, len(h))
	for k, v := range h {
		vv := make([]string, len(v))
		copy(vv, v)
		out[k] = vv
	}
	return out
}
