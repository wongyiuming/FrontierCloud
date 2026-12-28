package publicproxy

import (
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ReturnTarget rebuilds a relative business navigation from known paths and
// parameters. It never accepts credentials, nested redirects or URL fragments.
func ReturnTarget(raw string) (string, bool) {
	if len(raw) > 4096 || !strings.HasPrefix(raw, "/") || strings.ContainsAny(raw, "#\\") {
		return "", false
	}
	u, err := url.ParseRequestURI(raw)
	if err != nil || u.IsAbs() || u.Host != "" || u.RawPath != "" || u.Fragment != "" || u.Opaque != "" {
		return "", false
	}
	var keys string
	switch u.Path {
	case "/api/v1/media", "/api/v1/media/", "/account":
	case "/api/v1/media/music", "/api/v1/media/video":
		keys = "include_hidden"
	case "/api/v1/media/music/category", "/api/v1/media/video/category":
		keys = "path direct include_hidden track"
	case "/api/v1/media/lyrics":
		keys = "track resource_id"
	case "/karaoke/":
		keys = "media"
	default:
		return "", false
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return "", false
	}
	for key, values := range q {
		if len(values) != 1 || key == "" || strings.ContainsAny(key, " \t\r\n") || !strings.Contains(" "+keys+" ", " "+key+" ") {
			return "", false
		}
		v := values[0]
		if len(v) > 2048 || !utf8.ValidString(v) || strings.IndexFunc(v, unicode.IsControl) >= 0 || strings.ContainsAny(v, "\\?#") || strings.HasPrefix(v, "/") || strings.Contains(v, "://") {
			return "", false
		}
		if (key == "include_hidden" || key == "direct") && v != "true" && v != "false" && v != "0" && v != "1" {
			return "", false
		}
	}
	return (&url.URL{Path: u.Path, RawQuery: q.Encode()}).String(), true
}

func LoginLocation(raw string) string {
	target, ok := ReturnTarget(raw)
	if !ok {
		return "/auth"
	}
	return "/auth?return_to=" + url.QueryEscape(target)
}

func loginRedirect(path, location string) bool {
	if path == "/karaoke" {
		if target, ok := ReturnTarget(location); ok && target == location {
			base, _, _ := strings.Cut(target, "?")
			return base == "/karaoke/"
		}
		path = "/karaoke/"
	}
	if path == "/account" || strings.HasPrefix(path, "/api/v1/media/") && pageRoute(path) && path != "/api/v1/media/" || path == "/karaoke/" {
		if location == "/auth" {
			return true
		}
		raw, ok := strings.CutPrefix(location, "/auth?return_to=")
		target, err := url.QueryUnescape(raw)
		base, _, _ := strings.Cut(target, "?")
		return ok && err == nil && base == path && LoginLocation(target) == location
	}
	return false
}
