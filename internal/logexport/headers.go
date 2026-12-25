// Package logexport sends bounded operational events to an optional OTLP/HTTP receiver.
package logexport

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"

	"golang.org/x/net/http/httpguts"
)

const (
	headersFile = "otlp_logs_headers"
	maxHeaders  = 8192
)

// Read credentials only in Web. The secret volume never reaches Nginx.
// Accept the standard OTLP environment encoding for both secret sources.
func headers(dir, inline string) (http.Header, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	info, err := root.Lstat(headersFile)
	if errors.Is(err, os.ErrNotExist) {
		return parseHeaders(inline)
	}
	if err != nil {
		return nil, err
	}
	if inline != "" || !info.Mode().IsRegular() || info.Size() > maxHeaders {
		return nil, errors.New("invalid or ambiguous OTLP headers")
	}
	f, err := root.Open(headersFile)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	current, err := f.Stat()
	if err != nil || !os.SameFile(current, info) {
		return nil, errors.New("OTLP header file changed")
	}
	b, err := io.ReadAll(io.LimitReader(f, maxHeaders+1))
	if err != nil || len(b) > maxHeaders || len(strings.TrimSpace(string(b))) == 0 {
		return nil, errors.New("invalid OTLP header file")
	}
	return parseHeaders(strings.TrimSpace(string(b)))
}

func parseHeaders(raw string) (http.Header, error) {
	h := make(http.Header)
	if raw == "" {
		return h, nil
	}
	invalid := errors.New("invalid OTLP header")
	if len(raw) > maxHeaders {
		return nil, invalid
	}
	for part := range strings.SplitSeq(raw, ",") {
		name, value, ok := strings.Cut(part, "=")
		name = http.CanonicalHeaderKey(strings.TrimSpace(name))
		value, err := url.PathUnescape(strings.TrimSpace(value))
		if !ok || err != nil || !httpguts.ValidHeaderFieldName(name) || !httpguts.ValidHeaderFieldValue(value) || value == "" || h.Get(name) != "" {
			return nil, invalid
		}
		switch name {
		case "Host", "Connection", "Content-Length", "Content-Type", "Transfer-Encoding", "Content-Encoding", "Trailer", "Upgrade", "Proxy-Authorization", "Expect":
			return nil, invalid
		}
		h.Set(name, value)
	}
	return h, nil
}
