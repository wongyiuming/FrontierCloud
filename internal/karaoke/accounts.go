package karaoke

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/netip"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wongyiuming/frontiercloud/internal/logsafe"
	"github.com/wongyiuming/frontiercloud/internal/network"
	"github.com/wongyiuming/frontiercloud/internal/protocol"
	"github.com/wongyiuming/frontiercloud/internal/store"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

const DefaultQuota = 200 * 1024 * 1024
const dummyHash = "scrypt$16384$8$1$AAAAAAAAAAAAAAAAAAAAAA$pBvZM-z6uzE8Uh2oYD3DkPSoiN84wwWjaC8fzHz1HF8"

var challengeID = regexp.MustCompile(`^[a-f0-9]{32}$`)
var sessionToken = regexp.MustCompile(`^[a-zA-Z0-9_-]{43}$`)

type Error struct {
	FlowExpired bool
	Status      int
	Detail      string
	Captcha     bool
	RetryAfter  int
}

func (e *Error) Error() string { return e.Detail }
func unavailable() error {
	return &Error{Status: 503, Detail: "账号服务暂不可用，请稍后重试"}
}

type Service struct {
	repo              store.KaraokeRepository
	secrets           string
	keyMu             sync.Mutex
	nodes             store.NodeRepository
	cache             Cache
	sessionWrites     [256]sync.Mutex
	recoverRecordings func(context.Context, string) error
}

func (s *Service) ConfigureRecordings(recover func(context.Context, string) error) {
	s.recoverRecordings = recover
}

type Session struct{ Token, CSRF string }
type RequestInfo struct {
	IP, RequestID, TraceID, Reason, SessionScope string
	OwnershipVerified                            bool
	Addresses                                    []string
}

func New(repo store.KaraokeRepository, nodes store.NodeRepository, cache Cache) *Service {
	return &Service{repo: repo, nodes: nodes, cache: cache}
}
func (s *Service) RequireMaster(ctx context.Context) error {
	n, err := s.nodes.ReadIdentity(ctx)
	if err != nil {
		return err
	}
	if n.Role != "Master" {
		return &Error{Status: 409, Detail: "账号与录音管理仅由 Master 提供"}
	}
	return nil
}
func (s *Service) RequireIdentityAuthority(ctx context.Context) error {
	n, err := s.nodes.ReadIdentity(ctx)
	if err != nil {
		return unavailable()
	}
	if n.Role != "Master" && n.Role != "Standalone" {
		return &Error{Status: 403, Detail: "请在公共入口使用账号服务"}
	}
	return nil
}
func randomToken(size int) (string, error) {
	value := make([]byte, size)
	_, err := rand.Read(value)
	return protocol.Encode(value), err
}
func hash(value string) string { h := sha256.Sum256([]byte(value)); return hex.EncodeToString(h[:]) }
func (s *Service) createSession(ctx context.Context, user store.KaraokeUser, epoch int64, proof string) (Session, error) {
	if s.cache == nil {
		return Session{}, unavailable()
	}
	token, err := randomToken(32)
	if err != nil {
		return Session{}, err
	}
	csrf, err := randomToken(24)
	if err != nil {
		return Session{}, err
	}
	if err := s.cache.SaveSession(ctx, SessionPrefix+hash(token), user.ID, csrf, CredentialFingerprint(user.PasswordHash, epoch), proof); err != nil {
		return Session{}, unavailable()
	}
	return Session{token, csrf}, nil
}
func publicError(err error) error {
	switch {
	case errors.Is(err, store.ErrUserExists):
		return &Error{Status: 400, Detail: err.Error()}
	case errors.Is(err, store.ErrRegistrationLimit):
		return &Error{Status: 429, Detail: err.Error()}
	case errors.Is(err, store.ErrUserMissing):
		return &Error{Status: 404, Detail: err.Error()}
	case errors.Is(err, store.ErrUserBlocked):
		return &Error{Status: 403, Detail: err.Error()}
	case errors.Is(err, store.ErrUserQuota), errors.Is(err, store.ErrAccountConflict), errors.Is(err, store.ErrNodeState):
		return &Error{Status: 409, Detail: err.Error()}
	default:
		return err
	}
}
func normalizeAddresses(values []string) ([]string, error) {
	if len(values) > 8 {
		return nil, &Error{Status: 400, Detail: "网络地址过多"}
	}
	unique := map[string]bool{}
	result := []string{}
	for _, raw := range values {
		ip, err := network.Normalize(raw)
		if err != nil {
			return nil, &Error{Status: 400, Detail: "网络地址无效"}
		}
		addr, _ := netip.ParseAddr(ip)
		if addr.IsUnspecified() || addr.IsMulticast() {
			return nil, &Error{Status: 400, Detail: "网络地址无效"}
		}
		if !unique[ip] {
			result = append(result, ip)
			unique[ip] = true
		}
	}
	sort.Strings(result)
	return result, nil
}
func audit(info RequestInfo, action, result string) store.KaraokeAudit {
	return store.KaraokeAudit{Action: action, Result: result, IP: info.IP, RequestID: info.RequestID, TraceID: info.TraceID, Addresses: info.Addresses}
}
func registrationDay() string {
	return time.Now().In(time.FixedZone("Asia/Shanghai", 8*3600)).Format("20060102")
}

func (s *Service) admit(ctx context.Context, action, ip, account string) error {
	if s.cache == nil {
		return unavailable()
	}
	allowed, err := s.cache.ReserveRequest(ctx, action, ip, account)
	if err != nil {
		return unavailable()
	}
	if !allowed {
		return &Error{Status: 429, Detail: "请求过于频繁，请稍后重试", RetryAfter: 60}
	}
	return nil
}

func (s *Service) Register(ctx context.Context, flow *Flow, username, password, confirm, challenge, captcha string, info RequestInfo) error {
	if err := s.RequireIdentityAuthority(ctx); err != nil {
		return err
	}
	account := cases.Fold().String(norm.NFKC.String(pythonStrip(username)))
	if err := s.admit(ctx, "register", info.IP, account); err != nil {
		return err
	}
	addresses, err := normalizeAddresses(info.Addresses)
	if err != nil {
		return err
	}
	info.Addresses = addresses
	day := registrationDay()
	counts, err := s.repo.RegistrationCounts(ctx, info.IP, day)
	if err != nil {
		return err
	}
	if counts.Failures >= 20 || counts.Successes >= 3 {
		return publicError(store.ErrRegistrationLimit)
	}
	failure := func(err error) error {
		a := audit(info, "register", "failure")
		a.Detail = map[string]any{"reason": "validation-or-duplicate"}
		if auditErr := s.repo.RegistrationFailure(ctx, info.IP, day, a); auditErr != nil {
			return auditErr
		}
		return err
	}
	valid, err := s.consumeCaptcha(ctx, flow, "register", challenge, captcha)
	if err != nil {
		return err
	}
	if !valid {
		return failure(&Error{Status: 400, Detail: "验证码无效或已过期"})
	}
	name, key, err := NormalizeUsername(username)
	if err != nil {
		return failure(&Error{Status: 400, Detail: err.Error()})
	}
	if password != confirm {
		return failure(&Error{Status: 400, Detail: "两次输入的密码不一致"})
	}
	if err := ValidatePassword(password); err != nil {
		return failure(&Error{Status: 400, Detail: err.Error()})
	}
	encoded, err := HashPassword(ctx, password)
	if err != nil {
		return err
	}
	idBytes := make([]byte, 16)
	if _, err := rand.Read(idBytes); err != nil {
		return err
	}
	user := store.KaraokeUser{ID: hex.EncodeToString(idBytes), Username: name, NameKey: key, PasswordHash: encoded, Status: "active", Quota: DefaultQuota, CreatedAt: time.Now().Unix()}
	if err := s.repo.RegisterUser(ctx, user, info.IP, day, audit(info, "register", "success")); err != nil {
		if errors.Is(err, store.ErrUserExists) {
			return failure(&Error{Status: 400, Detail: "无法完成注册，请检查用户名和提交信息"})
		}
		return publicError(err)
	}
	return nil
}
func (s *Service) Login(ctx context.Context, flow *Flow, username, password, challenge, captcha string, info RequestInfo) (Session, error) {
	if err := s.RequireIdentityAuthority(ctx); err != nil {
		return Session{}, err
	}
	if s.cache == nil {
		return Session{}, unavailable()
	}
	addresses, err := normalizeAddresses(info.Addresses)
	if err != nil {
		return Session{}, err
	}
	info.Addresses = addresses
	_, key, err := NormalizeUsername(username)
	if err != nil {
		key = ""
	}
	failureKey := "karaoke:login-fail:" + hash(info.IP+":"+key)
	if err := s.admit(ctx, "login", info.IP, key); err != nil {
		return Session{}, err
	}
	count, err := s.cache.Counter(ctx, failureKey)
	if err != nil {
		return Session{}, unavailable()
	}
	captchaVerified := false
	if count >= 3 {
		valid, err := s.consumeCaptcha(ctx, flow, "login", challenge, captcha)
		if err != nil {
			return Session{}, err
		}
		if !valid {
			return Session{}, &Error{Status: 400, Detail: "第 4 次登录起必须完成验证码", Captcha: true}
		}
		captchaVerified = true
	}
	count, err = s.cache.ReserveLogin(ctx, failureKey, captchaVerified)
	if err != nil {
		return Session{}, unavailable()
	}
	if count < 0 {
		return Session{}, &Error{Status: 400, Detail: "第 4 次登录起必须完成验证码", Captcha: true}
	}
	user, err := s.repo.UserByName(ctx, key)
	if err != nil {
		return Session{}, err
	}
	encoded := dummyHash
	if user != nil {
		encoded = user.PasswordHash
	}
	verified, err := VerifyPassword(ctx, password, encoded)
	if err != nil {
		return Session{}, err
	}
	if !verified || user == nil || user.Status != "active" {
		if user != nil && user.Status == "active" {
			if err = s.failedProof(ctx, *user, info, "login"); err != nil {
				return Session{}, err
			}
		} else {
			a := audit(info, "login", "failure")
			if user != nil {
				a.UserID = user.ID
			}
			if err = s.repo.AccountAudit(ctx, a); err != nil {
				return Session{}, err
			}
		}
		return Session{}, &Error{Status: 401, Detail: "用户名或密码错误", Captcha: count >= 3}
	}
	state, err := s.repo.AuthState(ctx, user.ID)
	if err != nil {
		return Session{}, unavailable()
	}
	if err := admitState(state); err != nil {
		return Session{}, err
	}
	if state.Factor == "password" {
		return s.completePasswordLogin(ctx, flow, *user, state, failureKey, info)
	}
	stage := "verify"
	if state.Factor == "unbound" {
		stage = "bind"
	} else if state.Factor != "bound" {
		return Session{}, &Error{Status: 409, Detail: "账号需要完成受控恢复"}
	}
	return Session{}, s.begin(ctx, flow, *user, state, stage, failureKey)
}
func CredentialFingerprint(passwordHash string, epoch int64) string {
	return hash("public-v3:" + strconv.FormatInt(epoch, 10) + ":" + passwordHash)
}

func SessionScope(token string) string {
	if !sessionToken.MatchString(token) {
		return ""
	}
	return hash("public-scope:" + token)[:32]
}

// MusicPromptScope groups reminder timestamps across logins of the same
// account. It is never accepted as a session or a playback authorization.
func MusicPromptScope(userID string) string {
	return hash("music-prompt:" + userID)[:32]
}

func (s *Service) ActiveSessionDigest(ctx context.Context, digest string) (bool, error) {
	if len(digest) != 64 || strings.ToLower(digest) != digest {
		return false, nil
	}
	if _, err := hex.DecodeString(digest); err != nil {
		return false, nil
	}
	user, err := s.resolveSession(ctx, digest, "", "", sessionCheck{optional: true})
	return user != nil, err
}

func (s *Service) CurrentUser(ctx context.Context, token, cookieCSRF, supplied string, mutation, optional bool) (*store.KaraokeUser, error) {
	if !sessionToken.MatchString(token) {
		if optional {
			return nil, nil
		}
		return nil, &Error{Status: 401, Detail: "请先登录"}
	}
	return s.resolveSession(ctx, hash(token), cookieCSRF, supplied, sessionCheck{mutation: mutation, optional: optional})
}

// RenewSession keeps the credential and its scope stable across tabs and playback.
func (s *Service) RenewSession(ctx context.Context, session Session, supplied string) (*store.KaraokeUser, error) {
	if !sessionToken.MatchString(session.Token) {
		return nil, &Error{Status: 401, Detail: "请先登录"}
	}
	return s.resolveSession(ctx, hash(session.Token), session.CSRF, supplied, sessionCheck{renew: true})
}

type sessionCheck struct {
	mutation, optional, renew bool
}

func (s *Service) resolveSession(ctx context.Context, digest, cookieCSRF, supplied string, check sessionCheck) (*store.KaraokeUser, error) {
	if err := s.RequireIdentityAuthority(ctx); err != nil {
		return nil, err
	}
	unauth := func(detail string) (*store.KaraokeUser, error) {
		if check.optional {
			return nil, nil
		}
		return nil, &Error{Status: 401, Detail: detail}
	}

	if s.cache == nil {
		return nil, unavailable()
	}
	key := SessionPrefix + digest
	value, err := s.cache.Session(ctx, key)
	if err != nil {
		return nil, unavailable()
	}
	proof := value["mfa"]
	if len(value["csrf"]) != 32 || proof == "" || value["user_id"] == "" || value["password_fp"] == "" || value["generation"] == "" {
		return unauth("登录已失效")
	}
	if (check.mutation || check.renew) && (cookieCSRF == "" || supplied == "" || subtle.ConstantTimeCompare([]byte(cookieCSRF), []byte(supplied)) != 1 || subtle.ConstantTimeCompare([]byte(cookieCSRF), []byte(value["csrf"])) != 1) {
		return nil, &Error{Status: 403, Detail: "请求校验失败"}
	}
	user, err := s.repo.UserByID(ctx, value["user_id"])
	if err != nil {
		return nil, err
	}
	if user == nil || user.Status != "active" {
		if err := s.cache.Delete(ctx, key); err != nil {
			return nil, unavailable()
		}
		return unauth("登录已失效")
	}
	state, err := s.repo.AuthState(ctx, user.ID)
	if err != nil {
		return nil, unavailable()
	}
	if state.SessionProof() != proof {
		return unauth("登录已失效")
	}
	valid, err := s.cache.UseSession(ctx, key, user.ID, value["csrf"], CredentialFingerprint(user.PasswordHash, state.Epoch), proof, check.renew)
	if err != nil {
		return nil, unavailable()
	}
	if !valid {
		return unauth("登录已失效")
	}
	user.SessionEpoch, user.SessionProof = state.Epoch, proof
	return user, nil
}
func (s *Service) Logout(ctx context.Context, user store.KaraokeUser, token string, info RequestInfo) error {
	if s.cache == nil {
		return unavailable()
	}
	lock := s.sessionWriteLock(token)
	lock.Lock()
	defer lock.Unlock()
	if err := s.cache.Delete(ctx, SessionPrefix+hash(token)); err != nil {
		return unavailable()
	}
	a := audit(info, "logout", "success")
	a.UserID = user.ID
	return s.repo.AccountAudit(ctx, a)
}
func (s *Service) ListUsers(ctx context.Context, q, status string, page, size int) (store.UserPage, error) {
	if err := s.RequireMaster(ctx); err != nil {
		return store.UserPage{}, err
	}
	return s.repo.FilterUsers(ctx, q, status, page, size)
}
func (s *Service) MutateUser(ctx context.Context, id, action string, quota int64, info RequestInfo, actor string) error {
	if err := s.RequireMaster(ctx); err != nil {
		return err
	}
	if !challengeID.MatchString(id) {
		return publicError(store.ErrUserMissing)
	}
	if action == "ban" || action == "unban" {
		if s.cache == nil {
			return unavailable()
		}
		if err := s.cache.RevokeUser(ctx, id); err != nil {
			return unavailable()
		}
	}
	a := audit(info, "admin-user-"+action, "success")
	a.Detail = map[string]any{"actor": hash(actor)[:16], "reason": info.Reason}
	return publicError(s.repo.MutateUser(ctx, id, action, quota, a))
}

func (s *Service) DeleteUser(ctx context.Context, id string, info RequestInfo, actor string, expected *store.KaraokeUser) (bool, bool, error) {
	if actor != "" {
		if err := s.RequireMaster(ctx); err != nil {
			return false, false, err
		}
	}
	if err := s.RequireIdentityAuthority(ctx); err != nil {
		return false, false, err
	}
	if !challengeID.MatchString(id) {
		return false, false, publicError(store.ErrUserMissing)
	}
	if s.cache == nil {
		return false, false, unavailable()
	}
	a := audit(info, "account-delete", "pending")
	if actor != "" {
		a.Action = "admin-user-delete"
		a.Detail = map[string]any{"actor": hash(actor)[:16], "reason": info.Reason}
	}
	if actor == "" && (expected == nil || expected.ID != id || expected.Status != "active") {
		return false, false, publicError(store.ErrAccountConflict)
	}
	found, err := s.repo.StageUserDeletion(ctx, id, expected, a)
	if err != nil || !found {
		return found, !found, publicError(err)
	}
	// Only a committed deletion may revoke sessions. The durable status and
	// epoch already deny access if Redis fails during this cleanup.
	if err := s.cache.RevokeUser(ctx, id); err != nil {
		return true, false, nil
	}
	if s.recoverRecordings != nil {
		if err := s.recoverRecordings(ctx, id); err != nil {
			return true, false, nil
		}
	}
	complete, err := s.repo.FinishUserDeletion(ctx, id, a)
	if err != nil {
		// Staging already committed and invalidated the session. A cleanup
		// failure cannot undo acceptance or ask the owner to sign in again.
		reason := logsafe.ErrorType(err)
		if errors.Is(err, store.ErrRecordingUsageMismatch) {
			reason = "recording_usage_mismatch"
		}
		slog.Warn("account deletion deferred", "error_type", reason)
		return true, false, nil
	}
	return true, complete, nil
}
