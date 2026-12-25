package store

import "context"

type ObservationFilter struct {
	PublicIP, WebRTCIP, MatchMode, View string
	Page, PageSize                      int
}
type Observation struct {
	NodeID        string  `json:"observation_node_id,omitempty"`
	Verification  string  `json:"verification_status"`
	ClientIP      string  `json:"client_ip"`
	WebRTCIP      *string `json:"webrtc_ip"`
	Count         int64   `json:"observation_count"`
	MatchingCount int64   `json:"declared_http_match_count"`
	FirstSeen     string  `json:"first_seen"`
	LastSeen      string  `json:"last_seen"`
	Outcome       string  `json:"outcomes"`
}
type ObservationGroup struct {
	Key           string        `json:"key"`
	RelationCount int           `json:"relation_count"`
	Count         int64         `json:"observation_count"`
	FirstSeen     string        `json:"first_seen"`
	LastSeen      string        `json:"last_seen"`
	Relations     []Observation `json:"relations"`
}
type ObservationSummary struct {
	Attempts []ClientEvidenceAttempt
	Items    []Observation
	Groups   []ObservationGroup
	Total    int
}
type ClientEvidenceAttempt struct {
	ClientIP  string `json:"client_ip"`
	FirstSeen string `json:"first_seen"`
	LastSeen  string `json:"last_seen"`
	Count     int64  `json:"sampled_count"`
}
type ObservationRepository interface {
	RecordObservations(context.Context, string, []string, string) error
	Observations(context.Context, ObservationFilter) (ObservationSummary, error)
}
