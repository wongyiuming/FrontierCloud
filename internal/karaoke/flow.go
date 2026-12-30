package karaoke

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"time"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

const FlowTTL = 1800
const ChallengeTTL = 300
const MaxAttempts = 5

// Flow is server-only. A pre-session grants no access to public data.
type Flow struct {
	key, previous                             string
	CSRF, Step                                string
	Expires                                   int64
	UserID, Proof, Sealed, FailureKey, Holder string
	Attempts                                  int
}

func invalidChallenge() *Error {
	return &Error{Status: 401, FlowExpired: true, Detail: "验证步骤无效或已过期，请重新登录"}
}
func badProof() *Error {
	return &Error{Status: 400, Detail: "验证未通过，请检查凭证或等待新的动态码"}
}
func admitState(v store.AuthState) error {
	now := time.Now().Unix()
	if v.LockedUntil > now {
		return &Error{Status: 429, Detail: "验证次数过多，请稍后再试", RetryAfter: int(v.LockedUntil - now)}
	}
	return nil
}

func (s *Service) failedProof(ctx context.Context, u store.KaraokeUser, info RequestInfo, action string) error {
	v, err := s.repo.AuthState(ctx, u.ID)
	if err != nil {
		return unavailable()
	}
	now := time.Now().Unix()
	if now-v.FailedAt > 900 {
		v.Failures = 0
	}
	if v.LockedUntil <= now {
		v.Failures++
		v.FailedAt = now
		if v.Failures >= 5 {
			v.LockedUntil = now + (15 << min(v.Failures-5, 4))
		}
	}
	a := audit(info, action, "failure")
	return publicError(s.repo.UpdateAuth(ctx, u, v, "", a))
}

func (s *Service) saveFlow(ctx context.Context, f *Flow, ttl int) error {
	if ttl > 0 {
		f.Expires = time.Now().Unix() + int64(ttl)
	}
	raw, err := json.Marshal(f)
	if err != nil {
		return err
	}
	ok, err := s.cache.Replace(ctx, f.key, f.previous, string(raw), ttl)
	if err != nil {
		return unavailable()
	}
	if !ok {
		return invalidChallenge()
	}
	f.previous = string(raw)
	return nil
}

func (s *Service) Cancel(ctx context.Context, f *Flow) error {
	ok, err := s.cache.Replace(ctx, f.key, f.previous, "", 0)
	if err != nil {
		return unavailable()
	}
	if !ok {
		return invalidChallenge()
	}
	return nil
}

func (s *Service) ReadFlow(ctx context.Context, token string) (*Flow, error) {
	if s.cache == nil {
		return nil, unavailable()
	}
	if !sessionToken.MatchString(token) {
		return nil, nil
	}
	key := flowPrefix + hash(token)
	raw, err := s.cache.Read(ctx, key)
	if err != nil {
		return nil, unavailable()
	}
	if raw == "" {
		return nil, nil
	}
	f := &Flow{key: key, previous: raw}
	if json.Unmarshal([]byte(raw), f) != nil || len(f.CSRF) != 32 {
		return nil, unavailable()
	}
	if f.Expires <= time.Now().Unix() || f.Attempts >= MaxAttempts {
		return nil, nil
	}
	return f, nil
}
func (s *Service) StartFlow(ctx context.Context, ip string) (*Flow, string, error) {
	if err := s.admit(ctx, "flow", ip, ""); err != nil {
		return nil, "", err
	}
	token, err := randomToken(32)
	if err != nil {
		return nil, "", err
	}
	csrf, err := randomToken(24)
	if err != nil {
		return nil, "", err
	}
	f := &Flow{key: flowPrefix + hash(token), CSRF: csrf, Step: "login"}
	if err = s.saveFlow(ctx, f, FlowTTL); err != nil {
		return nil, "", err
	}
	return f, token, nil
}

func (s *Service) begin(ctx context.Context, f *Flow, u store.KaraokeUser, v store.AuthState, step, failureKey string) error {
	if f.Step != "login" {
		return invalidChallenge()
	}
	if step == "bind" || step == "rebind" {
		sealed, err := s.newFactor(ctx, u)
		if err != nil {
			return err
		}
		f.Sealed = sealed
	}
	f.Step = step
	f.UserID = u.ID
	f.Proof = CredentialFingerprint(u.PasswordHash, v.Epoch)
	f.FailureKey = failureKey
	return s.saveFlow(ctx, f, ChallengeTTL)
}

func (s *Service) flowState(ctx context.Context, f *Flow) (*store.KaraokeUser, store.AuthState, error) {
	var empty store.AuthState
	if f.UserID == "" || f.Expires <= time.Now().Unix() || f.Attempts >= MaxAttempts {
		return nil, empty, invalidChallenge()
	}
	u, err := s.repo.UserByID(ctx, f.UserID)
	if err != nil {
		return nil, empty, unavailable()
	}
	if u == nil || u.Status != "active" {
		return nil, empty, invalidChallenge()
	}
	v, err := s.repo.AuthState(ctx, u.ID)
	if err != nil {
		return nil, empty, unavailable()
	}
	if f.Proof != CredentialFingerprint(u.PasswordHash, v.Epoch) ||
		f.Step == "bind" && v.Factor != "unbound" || f.Step == "verify" && v.Factor != "bound" ||
		f.Step == "rebind" && (v.Factor == "unbound" || v.Factor == "password" && f.Holder == "") {
		return nil, empty, invalidChallenge()
	}
	return u, v, nil
}

func (s *Service) Enrollment(ctx context.Context, f *Flow) (string, string, error) {
	if f.Step == "login" {
		return "", "", nil
	}
	user, _, err := s.flowState(ctx, f)
	if err != nil {
		return "", "", err
	}
	if f.Step != "bind" && f.Step != "rebind" {
		return "", "", nil
	}
	secret, err := s.openFactor(ctx, user.ID, f.Sealed)
	if err != nil {
		return "", "", err
	}
	qr, err := enrollmentQR(user.Username, secret)
	return secret, qr, err
}

type Verified struct {
	Session Session
	Codes   []string
	Relogin bool
}

func (s *Service) Verify(ctx context.Context, f *Flow, code string, info RequestInfo) (Verified, error) {
	empty := Verified{}
	if f.Step != "bind" && f.Step != "verify" && f.Step != "rebind" {
		return empty, invalidChallenge()
	}
	user, v, err := s.flowState(ctx, f)
	if err != nil {
		return empty, err
	}
	if err = admitState(v); err != nil {
		return empty, err
	}
	if err = s.admit(ctx, f.Step, info.IP, user.ID); err != nil {
		return empty, err
	}
	sealed, last := v.Seed, v.LastStep
	if f.Step != "verify" {
		sealed, last = f.Sealed, 0
	}
	secret, err := s.openFactor(ctx, user.ID, sealed)
	if err != nil {
		return empty, err
	}
	now := time.Now()
	step, ok := acceptedStep(secret, code, now, last)
	if !ok {
		f.Attempts++
		if err = s.saveFlow(ctx, f, 0); err != nil {
			return empty, err
		}
		if err = s.failedProof(ctx, *user, info, "factor-"+f.Step); err != nil {
			return empty, err
		}
		if f.Attempts == MaxAttempts {
			return empty, invalidChallenge()
		}
		return empty, badProof()
	}
	if err = s.Cancel(ctx, f); err != nil {
		return empty, err
	}
	var result Verified
	v.LastStep = step
	v.Failures, v.LockedUntil, v.FailedAt = 0, 0, 0
	if f.Step != "verify" {
		v.Factor, v.Seed = "bound", sealed
		v.Epoch++
		v.GrantDigest, v.GrantUntil = "", 0
		result.Codes, err = generateCodes(user.ID, &v)
		if err != nil {
			return empty, err
		}
	}
	if f.Step == "rebind" {
		result.Relogin = true
		if err = s.repo.UpdateAuth(ctx, *user, v, "", audit(info, "factor-replacement", "success")); err != nil {
			return empty, publicError(err)
		}
		return result, nil
	}
	result.Session, err = s.finishLogin(ctx, *user, v, "totp", f.FailureKey, info)
	if err != nil {
		return empty, err
	}
	return result, nil
}

func (s *Service) completePasswordLogin(ctx context.Context, f *Flow, user store.KaraokeUser, v store.AuthState, failureKey string, info RequestInfo) (Session, error) {
	if f == nil || f.previous == "" || f.Step != "login" || v.Factor != "password" {
		return Session{}, invalidChallenge()
	}
	if err := s.Cancel(ctx, f); err != nil {
		return Session{}, err
	}
	return s.finishLogin(ctx, user, v, "password", failureKey, info)
}

// Both login methods consume the pre-session before issuing credentials. A
// concurrent account change must also win against the durable revision check.
func (s *Service) finishLogin(ctx context.Context, user store.KaraokeUser, v store.AuthState, proof, failureKey string, info RequestInfo) (Session, error) {
	if failureKey != "" && s.cache.Delete(ctx, failureKey) != nil {
		return Session{}, unavailable()
	}
	v.LastLogin = time.Now().Unix()
	v.Failures, v.LockedUntil, v.FailedAt = 0, 0, 0
	session, err := s.createSession(ctx, user, v.Epoch, proof)
	if err != nil {
		return Session{}, err
	}
	if err = s.repo.UpdateAuth(ctx, user, v, "", audit(info, "login", "success")); err != nil {
		_ = s.cache.Delete(ctx, SessionPrefix+hash(session.Token))
		return Session{}, publicError(err)
	}
	return session, nil
}

func (s *Service) Profile(ctx context.Context, u store.KaraokeUser) (store.AuthState, error) {
	v, err := s.repo.AuthState(ctx, u.ID)
	if err != nil {
		return store.AuthState{}, unavailable()
	}
	if v.FailedAt+900 < time.Now().Unix() {
		v.Failures = 0
	}
	return v, nil
}

func (s *Service) Recover(ctx context.Context, f *Flow, mode, username, password, code, recovery, challenge, captcha string, info RequestInfo) error {
	if f.Step != "login" || mode != "lost" && mode != "assisted" && mode != "forgot" {
		return invalidChallenge()
	}
	_, key, err := NormalizeUsername(username)
	if err != nil {
		key = ""
	}
	if err = s.admit(ctx, "recover", info.IP, key); err != nil {
		return err
	}
	ok, err := s.consumeCaptcha(ctx, f, "recover", challenge, captcha)
	if err != nil {
		return err
	}
	if !ok {
		return &Error{Status: 400, Detail: "验证码无效或已过期", Captcha: true}
	}
	user, err := s.repo.UserByName(ctx, key)
	if err != nil {
		return unavailable()
	}
	validPassword := false
	if mode == "lost" || mode == "assisted" {
		encoded := dummyHash
		if user != nil {
			encoded = user.PasswordHash
		}
		validPassword, err = VerifyPassword(ctx, password, encoded)
		if err != nil {
			return err
		}
	}
	if user == nil || user.Status != "active" {
		return badProof()
	}
	v, err := s.repo.AuthState(ctx, user.ID)
	if err != nil {
		return unavailable()
	}
	if err = admitState(v); err != nil {
		return err
	}
	if v.Factor != "bound" && (mode == "forgot" || v.Factor != "recovering") {
		return badProof()
	}
	secret, err := s.openFactor(ctx, user.ID, v.Seed)
	if err != nil {
		return err
	}
	now := time.Now()
	step := "rebind"
	valid := false
	switch mode {
	case "lost":
		valid = validPassword && consumeCode(user.ID, &v, recovery)
	case "assisted":
		valid = validPassword && v.GrantUntil > now.Unix() && subtle.ConstantTimeCompare([]byte(v.GrantDigest), []byte(hash("assist:"+user.ID+":"+recovery))) == 1
	case "forgot":
		matched, ok := acceptedStep(secret, code, now, v.LastStep)
		valid = ok && consumeCode(user.ID, &v, recovery)
		v.LastStep = matched
		step = "reset"
	}
	if !valid {
		if err = s.failedProof(ctx, *user, info, "recovery"); err != nil {
			return err
		}
		return badProof()
	}
	v.GrantDigest, v.GrantUntil = "", 0
	v.Epoch++
	if step == "rebind" {
		v.Factor = "recovering"
	}
	// Reserve this distinct pre-session once before changing durable
	// credentials. A second concurrent request cannot consume another code.
	if err = s.Cancel(ctx, f); err != nil {
		return err
	}
	f.previous = ""
	// A recovery challenge must never authorize against a coincidentally
	// matching epoch from a concurrent, unrelated change.
	err = s.repo.UpdateAuth(ctx, *user, v, "", audit(info, "recovery-"+mode, "pending"))
	if err != nil {
		return publicError(err)
	}
	return s.begin(ctx, f, *user, v, step, "")
}

func (s *Service) Reset(ctx context.Context, f *Flow, password, confirm string, info RequestInfo) error {
	if f.Step != "reset" {
		return invalidChallenge()
	}
	u, v, err := s.flowState(ctx, f)
	if err != nil {
		return err
	}
	if err = s.admit(ctx, "reset", info.IP, u.ID); err != nil {
		return err
	}
	next, err := newPassword(ctx, password, confirm)
	if err != nil {
		return err
	}
	if err = s.Cancel(ctx, f); err != nil {
		return err
	}
	v.Epoch++
	v.PasswordChanged = time.Now().Unix()
	v.FailedAt, v.Failures, v.LockedUntil = 0, 0, 0
	return publicError(s.repo.UpdateAuth(ctx, *u, v, next, audit(info, "password-reset", "success")))
}

func newPassword(ctx context.Context, password, confirm string) (string, error) {
	if password != confirm {
		return "", &Error{Status: 400, Detail: "两次输入的密码不一致"}
	}
	if err := ValidatePassword(password); err != nil {
		return "", &Error{Status: 400, Detail: err.Error()}
	}
	return HashPassword(ctx, password)
}

func IsExpired(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.FlowExpired
}
