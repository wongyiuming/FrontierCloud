package store

import (
	"context"
	"errors"
	"time"
)

var ErrPolicy = errors.New("invalid security policy operation")
var ErrQueryTimeout = errors.New("模糊查询计算超过 250ms，请增加 IP 片段长度")

type IPBan struct {
	ID        int64
	IP        string
	Kind      string
	ExpiresAt time.Time
}
type SecurityFilter struct {
	IP, MatchMode, Status, IPOrder, SortOrder string
	Page, PageSize                            int
	Window                                    int
}
type SecurityItem struct {
	IP          string  `json:"ip"`
	BanCount    int64   `json:"ban_count"`
	AttackCount int64   `json:"attack_count"`
	LastAttack  *string `json:"last_attack_at"`
	Status      string  `json:"status"`
	Active      bool    `json:"active"`
	Permanent   bool    `json:"permanent"`
	Whitelisted bool    `json:"whitelisted"`
	Kind        *string `json:"ban_kind"`
	BannedAt    *string `json:"banned_at,omitempty"`
	Reason      *string `json:"reason"`
}
type WhitelistItem struct {
    ProtectedBy string `json:"protected_by,omitempty"`
	IP          string  `json:"ip"`
	Note        string  `json:"note"`
	AttackCount int64   `json:"attack_count"`
	LastAttack  *string `json:"last_attack_at"`
}
type SecuritySummary struct {
	Events         []SecurityItem  `json:"events"`
	Whitelist      []WhitelistItem `json:"whitelist"`
	ActiveCount    int             `json:"active_ban_count"`
	WhitelistCount int             `json:"whitelist_count"`
	Total          int             `json:"-"`
}
type EdgeBan struct {
	IP        string
	ExpiresAt time.Time
	Permanent bool
}
type SecurityRepository interface {
	IPBlock(context.Context, string) (*IPBan, error)
	RecordInvalidAPI(context.Context, string, string, string, string, int, int, AdminAudit) (int, error)
	SetIPPolicy(context.Context, string, string, string, AdminAudit) (*IPBan, error)
	SecuritySummary(context.Context, SecurityFilter) (SecuritySummary, error)
	EdgeBans(context.Context) ([]EdgeBan, int64, error)
	AcknowledgeEdge(context.Context, int64) error
	EdgeProjection(context.Context) (int64, int64, error)
}

// InvalidPortRepository is used only by an authenticated host sensor after
// exposure classification and retransmission deduplication.
type InvalidPortRepository interface {
	RecordInvalidPort(context.Context, string, uint16, int, AdminAudit) (int, error)
}

// UnverifiedUDPRepository stores sampled, unauthenticated datagrams as audit
// observations only. The reporting node must be authenticated by the caller.
type UnverifiedUDPRepository interface {
	RecordUnverifiedUDPPort(context.Context, string, uint16, string, AdminAudit) error
}
