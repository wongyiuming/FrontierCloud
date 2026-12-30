package karaoke

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"

	"github.com/dchest/captcha"
)

func (s *Service) Captcha(ctx context.Context, flow *Flow, purpose, ip string) (string, error) {
	if purpose != "login" && purpose != "register" && purpose != "recover" {
		return "", invalidChallenge()
	}
	if err := s.admit(ctx, "captcha", ip, ""); err != nil {
		return "", err
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	challenge := hex.EncodeToString(id[:])
	digits := captcha.RandomDigits(6)
	for i := range digits {
		digits[i] += '0'
	}
	if err := s.cache.Captcha(ctx, flow.key, challenge, hash(purpose+":"+string(digits)), string(digits)); err != nil {
		return "", unavailable()
	}
	return challenge, nil
}

func challengeMedia(id, answer string, audio bool) ([]byte, string, error) {
	digits := []byte(answer)
	if len(digits) != 6 {
		return nil, "", &Error{Status: 404, Detail: "验证码已过期"}
	}
	for i, d := range digits {
		if d < '0' || d > '9' {
			return nil, "", unavailable()
		}
		digits[i] -= '0'
	}
	var b bytes.Buffer
	if audio {
		_, err := captcha.NewAudio(id, digits, "zh").WriteTo(&b)
		return b.Bytes(), "audio/wav", err
	}
	_, err := captcha.NewImage(id, digits, captcha.StdWidth, captcha.StdHeight).WriteTo(&b)
	return b.Bytes(), "image/png", err
}

func (s *Service) CaptchaImage(ctx context.Context, flow *Flow, id, ip string, audio bool) ([]byte, string, error) {
	if !challengeID.MatchString(id) {
		return nil, "", &Error{Status: 404, Detail: "验证码已过期"}
	}
	if err := s.admit(ctx, "image", ip, id); err != nil {
		return nil, "", err
	}
	answer, err := s.cache.CaptchaImage(ctx, flow.key, id)
	if err != nil {
		return nil, "", unavailable()
	}
	return challengeMedia(id, answer, audio)
}

func (s *Service) consumeCaptcha(ctx context.Context, f *Flow, purpose, id, answer string) (bool, error) {
	if !challengeID.MatchString(id) {
		return false, nil
	}
	want, err := s.cache.TakeCaptcha(ctx, f.key, id)
	if err != nil {
		return false, unavailable()
	}
	return want != "" && subtle.ConstantTimeCompare([]byte(want), []byte(hash(purpose+":"+pythonStrip(answer)))) == 1, nil
}
