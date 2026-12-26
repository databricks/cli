package cache

import (
	"encoding/json"
	"errors"
	"time"
)

// envelope is the frozen Format 1 layout. A new format gets its own directory
// next to v1/ instead of a new "v" value, so older releases never touch it.
type envelope struct {
	V         int             `json:"v"`
	Component string          `json:"component"`
	CreatedAt time.Time       `json:"created_at"`
	ExpiresAt time.Time       `json:"expires_at"`
	Payload   json.RawMessage `json:"payload"`
}

func encodeEnvelope(component string, createdAt, expiresAt time.Time, payload json.RawMessage) ([]byte, error) {
	if !createdAt.Before(expiresAt) {
		return nil, errors.New("cache: envelope expiry must be after creation")
	}
	if !json.Valid(payload) {
		return nil, errors.New("cache: envelope requires a valid JSON payload")
	}
	return json.Marshal(envelope{
		V:         formatVersion,
		Component: component,
		CreatedAt: createdAt.UTC().Round(0),
		ExpiresAt: expiresAt.UTC().Round(0),
		Payload:   payload,
	})
}

// parseEnvelope decodes a Format 1 envelope, reporting false if corrupt.
// A missing "payload" leaves Payload empty (rejected), while "payload": null
// yields []byte("null") (accepted). Component is checked only for non-emptiness
// so a later release can relax component naming without older sweepers deleting
// its entries.
func parseEnvelope(data []byte) (envelope, bool) {
	var e envelope
	if err := json.Unmarshal(data, &e); err != nil {
		return envelope{}, false
	}
	if e.V != formatVersion || e.Component == "" || len(e.Payload) == 0 ||
		e.CreatedAt.IsZero() || e.ExpiresAt.IsZero() || !e.CreatedAt.Before(e.ExpiresAt) {
		return envelope{}, false
	}
	return e, true
}

// checkFresh reports whether an entry may be served. The effective lifetime is
// min(expiresAt, createdAt+callerTTL), so lowering a TTL takes effect
// immediately. Entries created further ahead than maxClockSkew are rejected.
func checkFresh(createdAt, expiresAt, now time.Time, callerTTL, maxClockSkew time.Duration) bool {
	if !createdAt.Before(expiresAt) || createdAt.After(now.Add(maxClockSkew)) {
		return false
	}
	effectiveExpiry := expiresAt
	if ttlCap := createdAt.Add(callerTTL); ttlCap.Before(effectiveExpiry) {
		effectiveExpiry = ttlCap
	}
	return now.Before(effectiveExpiry)
}
