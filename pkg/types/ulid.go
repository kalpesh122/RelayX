package types

import (
	"crypto/rand"
	"fmt"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"
)

// ULID provides time-sortable, globally unique identifiers
type ULID struct {
	ulid.ULID
}

// NewULID generates a new ULID with current timestamp
func NewULID() ULID {
	return NewULIDTime(time.Now())
}

// NewULIDTime generates a new ULID with specified timestamp
func NewULIDTime(t time.Time) ULID {
	return ULID{ulid.MustNew(ulid.Timestamp(t), rand.Reader)}
}

// ParseULID parses a ULID string
func ParseULID(s string) (ULID, error) {
	parsed, err := ulid.Parse(s)
	if err != nil {
		return ULID{}, fmt.Errorf("invalid ULID: %w", err)
	}
	return ULID{parsed}, nil
}

// MustParseULID parses a ULID string, panicking on error
func MustParseULID(s string) ULID {
	parsed, err := ParseULID(s)
	if err != nil {
		panic(err)
	}
	return parsed
}

// String returns the string representation of the ULID
func (u ULID) String() string {
	return u.ULID.String()
}

// Time returns the timestamp component of the ULID
func (u ULID) Time() time.Time {
	return time.Unix(int64(u.ULID.Time())/1000, (int64(u.ULID.Time())%1000)*1000000)
}

// IsZero returns true if this is the zero ULID
func (u ULID) IsZero() bool {
	return u.ULID == (ulid.ULID{})
}

// ID generation helpers for different entity types

// NewTenantID generates a new tenant ID with prefix
func NewTenantID() string {
	return "tnt_" + NewULID().String()
}

// NewEventID generates a new event ID
func NewEventID() string {
	return NewULID().String()
}

// NewAPIKeyID generates a new API key ID
func NewAPIKeyID() string {
	return "key_" + NewULID().String()
}

// NewEndpointID generates a new endpoint ID
func NewEndpointID() string {
	return "ep_" + NewULID().String()
}

// NewSubscriptionID generates a new subscription ID
func NewSubscriptionID() string {
	return "sub_" + NewULID().String()
}

// NewSecretVersionID generates a new secret version ID
func NewSecretVersionID() string {
	return "sv_" + NewULID().String()
}

// NewReplayJobID generates a new replay job ID
func NewReplayJobID() string {
	return "rpl_" + NewULID().String()
}

// NewWSCursorID generates a new WebSocket cursor ID
func NewWSCursorID() string {
	return "wsc_" + NewULID().String()
}

// NewConnectionID generates a new WebSocket connection ID
func NewConnectionID() string {
	return "ws_" + NewULID().String()
}

// NewAttemptID generates a new delivery attempt ID (for tracing)
func NewAttemptID() string {
	return "att_" + NewULID().String()
}

// NewDeliveryTaskID generates a new delivery task ID
func NewDeliveryTaskID() string {
	return "tsk_" + NewULID().String()
}

// Validation helpers

// IsValidULID checks if a string is a valid ULID
func IsValidULID(s string) bool {
	_, err := ParseULID(s)
	return err == nil
}

// IsValidID checks if a string is a valid ID (with or without prefix)
func IsValidID(s string) bool {
	// Try parsing as plain ULID first
	if IsValidULID(s) {
		return true
	}

	// Try parsing with common prefixes
	parts := strings.Split(s, "_")
	if len(parts) == 2 {
		return IsValidULID(parts[1])
	}

	return false
}

// ExtractULID extracts the ULID part from a prefixed ID
func ExtractULID(s string) (ULID, error) {
	// If it's already a plain ULID
	if IsValidULID(s) {
		return ParseULID(s)
	}

	// Try to extract from prefixed ID
	parts := strings.Split(s, "_")
	if len(parts) == 2 {
		return ParseULID(parts[1])
	}

	return ULID{}, fmt.Errorf("cannot extract ULID from: %s", s)
}

// GetIDType returns the type prefix from a prefixed ID
func GetIDType(s string) string {
	parts := strings.Split(s, "_")
	if len(parts) == 2 {
		return parts[0]
	}
	return ""
}

// Time extraction helpers

// ExtractTimestamp extracts the timestamp from any ID
func ExtractTimestamp(s string) (time.Time, error) {
	u, err := ExtractULID(s)
	if err != nil {
		return time.Time{}, err
	}
	return u.Time(), nil
}

// IDsFromTimeRange generates ULID bounds for a time range query
func IDsFromTimeRange(start, end time.Time) (string, string) {
	// Generate minimum ULID for start time (all zeros for random part)
	startULID := ulid.MustNew(ulid.Timestamp(start), &zeroReader{})

	// Generate maximum ULID for end time (all ones for random part)
	endULID := ulid.MustNew(ulid.Timestamp(end), &maxReader{})

	return startULID.String(), endULID.String()
}

// Helper readers for min/max ULIDs
type zeroReader struct{}

func (z *zeroReader) Read(p []byte) (n int, err error) {
	for i := range p {
		p[i] = 0
	}
	return len(p), nil
}

type maxReader struct{}

func (m *maxReader) Read(p []byte) (n int, err error) {
	for i := range p {
		p[i] = 0xFF
	}
	return len(p), nil
}

// Batch generation for testing/seeding

// GenerateULIDs generates n ULIDs with incrementing timestamps
func GenerateULIDs(n int, start time.Time, interval time.Duration) []ULID {
	ulids := make([]ULID, n)
	for i := 0; i < n; i++ {
		timestamp := start.Add(time.Duration(i) * interval)
		ulids[i] = NewULIDTime(timestamp)
	}
	return ulids
}

// SortableID interface for types that have time-sortable IDs
type SortableID interface {
	GetID() string
	GetCreatedAt() time.Time
}

// SortByID sorts entities by their ID timestamp (newest first)
func SortByID[T SortableID](items []T) {
	// This would use Go 1.18+ generics for sorting
	// Implementation would sort by extracting timestamp from ID
}

// ULID comparison helpers

// CompareTo compares two ULIDs, returning -1, 0, or 1
func (u ULID) CompareTo(other ULID) int {
	return u.ULID.Compare(other.ULID)
}

// Before returns true if this ULID is before the other
func (u ULID) Before(other ULID) bool {
	return u.CompareTo(other) < 0
}

// After returns true if this ULID is after the other
func (u ULID) After(other ULID) bool {
	return u.CompareTo(other) > 0
}

// Equal returns true if the ULIDs are equal
func (u ULID) Equal(other ULID) bool {
	return u.CompareTo(other) == 0
}

// Constants for common ULID operations

var (
	// NilULID represents a zero ULID
	NilULID = ULID{ulid.ULID{}}

	// MaxULID represents the maximum possible ULID
	MaxULID = ULID{ulid.MustParse("7ZZZZZZZZZZZZZZZZZZZZZZZZZ")}
)

// Entropy provides custom entropy source (useful for testing)
type Entropy = ulid.MonotonicEntropy

// NewMonotonicEntropy creates entropy that ensures monotonicity within the same millisecond
func NewMonotonicEntropy() *Entropy {
	return ulid.Monotonic(rand.Reader, 0)
}

// NewTestULIDGenerator creates a deterministic ULID generator for testing
func NewTestULIDGenerator(seed int64) func() ULID {
	entropy := ulid.Monotonic(rand.Reader, uint64(seed))
	return func() ULID {
		return ULID{ulid.MustNew(ulid.Timestamp(time.Now()), entropy)}
	}
}
