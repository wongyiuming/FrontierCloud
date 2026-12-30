package publicproxy

import (
	"encoding/json"
	"net/http"
)

const accountPrefix = "/api/v1/karaoke/account/"

func publicWrite(path string) bool {
	return path == "/api/v1/media/playback" || path == "/api/v1/media/playback-continuity-diagnostics"
}
func preSessionRoute(path string) bool {
	switch path {
	case accountPrefix + "register", accountPrefix + "login", accountPrefix + "flow", accountPrefix + "verify", accountPrefix + "cancel", accountPrefix + "recover", accountPrefix + "reset", accountPrefix + "captcha":
		return true
	}
	return karaokeAccountRoute(path) && len(path) > len(accountPrefix+"captcha/") && path[:len(accountPrefix+"captcha/")] == accountPrefix+"captcha/"
}

func requestCookie(method, path, name string) bool {
	switch name {
	case "__Host-karaoke_flow":
		return preSessionRoute(path) || path == accountPrefix+"rebind"
	case "__Host-karaoke_csrf":
		return method != "GET" && method != "HEAD" && (publicWrite(path) || recordingControl(path) != "" || karaokeAccountRoute(path) && !preSessionRoute(path))
	case "__Host-karaoke_session":
		if karaokeCredentialsRoute(path) {
			return !preSessionRoute(path) || path == accountPrefix+"flow" || path == accountPrefix+"verify"
		}
		if path == "/account" || resourceRoute(path) || publicWrite(path) {
			return true
		}
		switch path {
		case "/api/v1/media/music", "/api/v1/media/video", "/api/v1/media/music/category", "/api/v1/media/video/category", "/api/v1/media/lyrics", "/karaoke", "/karaoke/", "/api/v1/karaoke/context", "/api/v1/karaoke/lyrics", "/api/v1/media/metadata", "/api/v1/media/lyrics/content", "/api/v1/media/catalog/categories", "/api/v1/media/catalog/media", "/api/v1/media/catalog/artwork":
			return true
		}
	}
	return false
}

// A password-only login completes here. All other successful login responses
// are intermediate challenges and may renew only the pre-session cookie.
func completedLogin(path string, status int, body []byte) bool {
	if path != accountPrefix+"login" || status != http.StatusOK {
		return false
	}
	var result map[string]string
	return json.Unmarshal(body, &result) == nil && len(result) == 2 &&
		result["step"] == "complete" && validHex(result["scope"], 32)
}

// A renewal may only return the public credentials already sent upstream.
// Use the matched public path because the upstream URL may include EdgePrefix.
func renewedCookie(path string, req *http.Request, status int, cookie *http.Cookie) bool {
	if req.Method != http.MethodPost || path != accountPrefix+"status" || status != http.StatusOK ||
		(cookie.Name != "__Host-karaoke_session" && cookie.Name != "__Host-karaoke_csrf") {
		return false
	}
	sent, err := req.Cookie(cookie.Name)
	return err == nil && sent.Value != "" && cookie.Value == sent.Value && cookie.MaxAge > 0
}

func responseCookie(path, name string, loginComplete bool) bool {
	if name == "__Host-karaoke_flow" {
		return preSessionRoute(path) || path == accountPrefix+"rebind"
	}
	if name != "__Host-karaoke_session" && name != "__Host-karaoke_csrf" {
		return false
	}
	switch path {
	case accountPrefix + "login":
		return loginComplete
	case accountPrefix + "verify", accountPrefix + "logout", accountPrefix + "logout-all", accountPrefix + "password", accountPrefix + "rebind", accountPrefix + "reset", "/api/v1/karaoke/account":
		return true
	}
	return false
}
