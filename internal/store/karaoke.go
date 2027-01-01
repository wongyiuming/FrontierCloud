package store

import (
	"context"
	"errors"
)

var ErrUserExists = errors.New("用户名已存在")
var ErrRegistrationLimit = errors.New("该公网 IP 今日注册次数已达上限")
var ErrUserMissing = errors.New("用户不存在")
var ErrUserBlocked = errors.New("账号已被封禁或删除")
var ErrAccountConflict = errors.New("账号状态已变化，请重新登录")
var ErrRecordingUsageMismatch = errors.New("recording usage remains without an inventory")
var ErrUserQuota = errors.New("新空间不能小于用户已使用空间")

type KaraokeUser struct {
	ID           string `json:"user_id"`
	Username     string `json:"username"`
	NameKey      string `json:"-"`
	PasswordHash string `json:"-"`
	Status       string `json:"status"`
	Quota        int64  `json:"quota_bytes"`
	Used         int64  `json:"used_bytes"`
	CreatedAt    int64  `json:"created_at"`
	UpdatedAt    int64  `json:"-"`
	// Session resolution pins both the credential version and proof for later owner writes.
	SessionEpoch int64  `json:"-"`
	SessionProof string `json:"-"`
}

// AuthState is versioned independently of recording and account lifecycle state.
// Never serialize credentials with public or administrative profile data.
type AuthState struct {
	Revision, Epoch, LastStep, LastLogin, PasswordChanged, Failures, FailedAt, LockedUntil, GrantUntil int64
	Factor                                                                                             string
	Seed, Codes, GrantDigest                                                                           string `json:"-"`
}

// SessionProof identifies the only proof a completed login can use in this state.
func (v AuthState) SessionProof() string {
	if v.LastLogin > 0 {
		switch v.Factor {
		case "bound":
			return "totp"
		case "password":
			return "password"
		}
	}
	return ""
}

type AccountEvent struct {
	Actor     string `json:"actor,omitempty"`
	Action    string `json:"action"`
	Result    string `json:"result"`
	Reason    string `json:"reason"`
	RequestID string `json:"request_id"`
	CreatedAt string `json:"created_at"`
}

type KaraokeAudit struct {
	UserID, Action, Result, IP, RequestID, TraceID string
	Addresses                                      []string
	Detail                                         map[string]any
}
type RegistrationCounts struct{ Failures, Successes int }
type RegistrationPolicy struct {
	Require2FA bool  `json:"require_2fa"`
	Revision   int64 `json:"revision"`
}

type UserPage struct {
	Items              []KaraokeUser
	Page, Pages, Total int
}
type KaraokeRepository interface {
	AuthState(context.Context, string) (AuthState, error)
	UpdateAuth(context.Context, KaraokeUser, AuthState, string, KaraokeAudit) error
	HasFactors(context.Context) (bool, error)
	AccountEvents(context.Context, string) ([]AccountEvent, error)
	FilterUsers(context.Context, string, string, int, int) (UserPage, error)
	UserByID(context.Context, string) (*KaraokeUser, error)
	UserByName(context.Context, string) (*KaraokeUser, error)
	RegistrationCounts(context.Context, string, string) (RegistrationCounts, error)
	RegistrationPolicy(context.Context) (RegistrationPolicy, error)
	SetRegistrationPolicy(context.Context, RegistrationPolicy, KaraokeAudit) (RegistrationPolicy, error)
	RegisterUser(context.Context, KaraokeUser, string, string, KaraokeAudit) error
	RegistrationFailure(context.Context, string, string, KaraokeAudit) error
	AccountAudit(context.Context, KaraokeAudit) error
	ListUsers(context.Context, string, int, int) (UserPage, error)
	MutateUser(context.Context, string, string, int64, KaraokeAudit) error
	StageUserDeletion(context.Context, string, *KaraokeUser, KaraokeAudit) (bool, error)
	FinishUserDeletion(context.Context, string, KaraokeAudit) (bool, error)
	DeletingUsers(context.Context, int) ([]string, error)
}
