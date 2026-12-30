package karaoke

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image/png"
	"io"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/protocol"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

// ConfigureFactors selects a private volume that is independent of database
// and media backups. No seed or decryption key is returned to an operator.
func (s *Service) ConfigureFactors(dir string) { s.secrets = dir }

func (s *Service) factorCipher(ctx context.Context, create bool) (cipher.AEAD, error) {
	s.keyMu.Lock()
	defer s.keyMu.Unlock()
	root, err := os.OpenRoot(s.secrets)
	if err != nil {
		return nil, unavailable()
	}
	defer root.Close()
	const name = "auth.key"
	info, err := root.Lstat(name)
	if create && errors.Is(err, os.ErrNotExist) {
		bound, e := s.repo.HasFactors(ctx)
		if e != nil || bound {
			return nil, unavailable()
		}
		var key [32]byte
		if _, e = rand.Read(key[:]); e != nil {
			return nil, unavailable()
		}
		out, e := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			return nil, unavailable()
		}
		_, e = out.Write(key[:])
		if e == nil {
			e = out.Sync()
		}
		if closeErr := out.Close(); e != nil || closeErr != nil {
			return nil, unavailable()
		}
		info, err = root.Lstat(name)
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() != 32 || runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		return nil, unavailable()
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, unavailable()
	}
	defer f.Close()
	var key [32]byte
	if _, err = io.ReadFull(f, key[:]); err != nil {
		return nil, unavailable()
	}
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, unavailable()
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func (s *Service) sealFactor(ctx context.Context, user string, secret string) (string, error) {
	aead, err := s.factorCipher(ctx, true)
	if err != nil {
		return "", err
	}
	return protocol.Encode(aead.Seal(nil, nil, []byte(secret), []byte("public-factor/v1:"+user))), nil
}
func (s *Service) openFactor(ctx context.Context, user, sealed string) (string, error) {
	aead, err := s.factorCipher(ctx, false)
	if err != nil {
		return "", err
	}
	raw, err := protocol.Decode(sealed)
	if err != nil {
		return "", unavailable()
	}
	secret, err := aead.Open(nil, nil, raw, []byte("public-factor/v1:"+user))
	if err != nil || len(secret) != 32 {
		return "", unavailable()
	}
	return string(secret), nil
}

func (s *Service) newFactor(ctx context.Context, user store.KaraokeUser) (string, error) {
	k, err := totp.Generate(totp.GenerateOpts{Issuer: "FrontierCloud", AccountName: user.Username})
	if err != nil {
		return "", unavailable()
	}
	return s.sealFactor(ctx, user.ID, k.Secret())
}

func enrollmentQR(name, secret string) (string, error) {
	raw, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	if err != nil {
		return "", unavailable()
	}
	k, err := totp.Generate(totp.GenerateOpts{Issuer: "FrontierCloud", AccountName: name, Secret: raw})
	if err != nil {
		return "", unavailable()
	}
	img, err := k.Image(360, 360)
	if err != nil {
		return "", unavailable()
	}
	var b bytes.Buffer
	if err = png.Encode(&b, img); err != nil {
		return "", unavailable()
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(b.Bytes()), nil
}

// Evaluate each RFC 6238 window separately to persist the precise accepted
// counter. The SQL revision check serializes concurrent responses.
func acceptedStep(secret, code string, now time.Time, previous int64) (int64, bool) {
	if len(code) != 6 || now.Unix() < 30 {
		return 0, false
	}
	for _, offset := range []int64{0, -1, 1} {
		counter := now.Unix()/30 + offset
		if counter <= previous {
			continue
		}
		ok, err := totp.ValidateCustom(code, secret, time.Unix(counter*30, 0), totp.ValidateOpts{Period: 30, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1})
		if err == nil && ok {
			return counter, true
		}
	}
	return 0, false
}
func generateCodes(user string, state *store.AuthState) ([]string, error) {
	codes, digests := make([]string, 8), make([]string, 8)
	for i := range codes {
		v, err := randomToken(20)
		if err != nil {
			return nil, err
		}
		codes[i] = v
		digests[i] = hash("recover:" + user + ":" + v)
	}
	raw, err := json.Marshal(digests)
	state.Codes = string(raw)
	return codes, err
}
func consumeCode(id string, state *store.AuthState, raw string) bool {
	var digests []string
	if json.Unmarshal([]byte(state.Codes), &digests) != nil {
		return false
	}
	candidate := hash("recover:" + id + ":" + strings.TrimSpace(raw))
	for i, d := range digests {
		if subtle.ConstantTimeCompare([]byte(d), []byte(candidate)) == 1 {
			next, err := json.Marshal(append(digests[:i], digests[i+1:]...))
			if err != nil {
				return false
			}
			state.Codes = string(next)
			return true
		}
	}
	return false
}
