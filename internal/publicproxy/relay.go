package publicproxy

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const relayReadLimit = 30 * time.Minute

var relayBearer = regexp.MustCompile(`^[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+$`)
var playbackPolicy = regexp.MustCompile(`^private, max-age=([1-9][0-9]?|[12][0-9]{2}|300)(, must-revalidate)?$`)
var relayRange = regexp.MustCompile(`^bytes=([0-9]+-[0-9]*|-[0-9]+)$`)

func resourceRoute(path string) bool {
	switch path {
	case "/api/v1/media/stream", "/api/v1/karaoke/stream", "/api/v1/media/cover":
		return true
	}
	return recordingRead(path)
}

func validResourceRequest(r *http.Request) bool {
	if !resourceRoute(r.URL.Path) || r.URL.ForceQuery {
		return false
	}
	if recordingRead(r.URL.Path) {
		return r.URL.RawQuery == ""
	}
	q := r.URL.Query()
	if r.URL.Path == "/api/v1/karaoke/stream" {
		return len(q) == 1 && len(q["media"]) == 1 && q.Get("media") != ""
	}
	if r.URL.Path == "/api/v1/media/cover" && r.Method != http.MethodGet {
		return false
	}
	for name, values := range q {
		if (name != "file_path" && name != "resource_id") || len(values) != 1 {
			return false
		}
	}
	id := q.Get("resource_id")
	return (q.Get("file_path") != "" || id != "") && (id == "" || validHex(id, 64))
}

// The authenticated Master chooses the endpoint. Never follow a redirect at
// the peer or let a redirect escape the direct-read API for this resource.
func validResourceResponse(path string, response *http.Response) bool {
	if len(response.Header.Values("X-Accel-Redirect")) != 0 {
		return false
	}
	locations := response.Header.Values("Location")
	if response.StatusCode < 300 || response.StatusCode >= 400 || response.StatusCode == http.StatusNotModified {
		return len(locations) == 0
	}
	if response.StatusCode != http.StatusTemporaryRedirect || len(locations) != 1 || path == "/api/v1/media/cover" {
		return false
	}
	u, err := url.Parse(locations[0])
	if err != nil || u.Scheme != "https" || u.User != nil || u.RawPath != "" || strings.Contains(locations[0], "#") {
		return false
	}
	endpoint, err := origin("https://" + u.Host)
	if err != nil || endpoint.Host != u.Host {
		return false
	}
	token, ok := strings.CutPrefix(u.RawQuery, "token=")
	if !ok || len(token) > 4096 || !relayBearer.MatchString(token) {
		return false
	}
	if recordingRead(path) {
		id, _ := recordingOperation(path)
		return u.Path == "/internal/v1/recordings/"+id
	}
	if resource, ok := strings.CutPrefix(u.Path, "/api/v1/media/master-direct/"); ok {
		ids := response.Header.Values("X-Media-Resource-ID")
		return validHex(resource, 64) && len(ids) == 1 && resource == ids[0]
	}
	object, ok := strings.CutPrefix(u.Path, "/internal/v1/media/")
	ids := response.Header.Values("X-Media-Object-ID")
	return ok && validHex(object, 64) && len(ids) == 1 && object == ids[0]
}

func (h *Handler) admitRelayBody(w http.ResponseWriter, r *http.Request) bool {
	if r.Body == nil || r.Body == http.NoBody {
		return true
	}
	// A native HTTP/2 request can have a body reader even after END_STREAM.
	// Verify EOF before forwarding and bound slow readers separately from streams.
	select {
	case h.bodies <- struct{}{}:
		defer func() { <-h.bodies }()
	default:
		fail(w, http.StatusServiceUnavailable)
		return false
	}
	controller := http.NewResponseController(w)
	if err := controller.SetReadDeadline(time.Now().Add(bodyReadTimeout)); err != nil {
		fail(w, http.StatusServiceUnavailable)
		return false
	}
	defer controller.SetReadDeadline(time.Time{})
	var probe [1]byte
	if _, err := io.ReadFull(r.Body, probe[:]); err != io.EOF {
		fail(w, http.StatusBadRequest)
		return false
	}
	return true
}

// Use separate streaming slots and a fixed Master transport. Only the
// Master authorizes a resource and chooses Local, Direct or Relay delivery.
func (h *Handler) serveRelay(w http.ResponseWriter, r *http.Request) {
	if len(r.Header.Values("Range")) > 1 || r.ContentLength > 0 || len(r.TransferEncoding) != 0 {
		fail(w, http.StatusBadRequest)
		return
	}
	if value := r.Header.Get("Range"); value != "" && (len(value) > 128 || !relayRange.MatchString(value)) {
		fail(w, http.StatusRequestedRangeNotSatisfiable)
		return
	}
	if !h.admitRelayBody(w, r) {
		return
	}
	select {
	case h.relays <- struct{}{}:
		defer func() { <-h.relays }()
	default:
		fail(w, http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), relayReadLimit)
	defer cancel()
	target := *h.master
	target.Path, target.RawQuery = r.URL.Path, r.URL.RawQuery
	out, err := http.NewRequestWithContext(ctx, r.Method, target.String(), nil)
	if err != nil {
		fail(w, http.StatusBadGateway)
		return
	}
	out.Host = h.public.Host
	for _, name := range []string{"Origin", "Sec-Fetch-Site", "Range", "If-Range", "If-None-Match", "If-Modified-Since"} {
		for _, value := range r.Header.Values(name) {
			out.Header.Add(name, value)
		}
	}
	if !copyAccountCookies(r, out) {
		fail(w, http.StatusBadRequest)
		return
	}
	if err = h.seal(ctx, out, nil, r); err != nil {
		fail(w, http.StatusServiceUnavailable)
		return
	}
	if h.masterEdge {
		out.URL.Path = EdgePrefix + out.URL.Path
	}
	response, err := h.relayTransport.RoundTrip(out)
	if err != nil {
		fail(w, http.StatusBadGateway)
		return
	}
	defer response.Body.Close()
	if !validConnection(response.Header) || !validResourceResponse(r.URL.Path, response) || r.Method != http.MethodHead && response.StatusCode != http.StatusNotModified && response.ProtoMajor == 1 && response.ContentLength < 0 && len(response.TransferEncoding) == 0 {
		fail(w, http.StatusBadGateway)
		return
	}
	controller := http.NewResponseController(w)
	if err = controller.SetWriteDeadline(time.Now().Add(relayReadLimit)); err != nil {
		fail(w, http.StatusServiceUnavailable)
		return
	}
	defer controller.SetWriteDeadline(time.Time{})
	// Placement IDs authenticate the redirect above and stay on the peer hop.
	for _, name := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges", "ETag", "Last-Modified", "Retry-After", "Content-Disposition", "Location"} {
		for _, value := range response.Header.Values(name) {
			w.Header().Add(name, value)
		}
	}
	policies := response.Header.Values("Cache-Control")
	if r.URL.Path == "/api/v1/media/stream" && (response.StatusCode == 200 || response.StatusCode == 206) && len(policies) == 1 && playbackPolicy.MatchString(policies[0]) && len(response.Header.Values("Age")) == 0 {
		w.Header().Set("Cache-Control", policies[0])
	} else {
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("Pragma", "no-cache")
	}
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(response.StatusCode)
	if _, err := io.CopyBuffer(flushWriter{w: w, controller: controller}, readerOnly{response.Body}, make([]byte, 32<<10)); err != nil {
		panic(http.ErrAbortHandler)
	}
}
