// Package publicproxy implements bounded public business forwarding and the
// versioned node-authenticated peer protocol. It does not activate an ingress
// or register routes. Master must mount its verifier on a dedicated trusted
// listener and read current Master-owned ingress state on every request.
package publicproxy

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/network"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
	"golang.org/x/net/idna"
)

const (
	// Older portal HTML and status do not distinguish an unavailable
	// renderer from an authoritative shutdown.
	PortalProtocolHeader       = "X-Fc-Portal"
	PortalProtocol             = "2"
	maxRequestBody             = 8192
	maxQuery                   = 4096
	maxHeaderValue             = 8192
	requestTimeout             = 30 * time.Second
	bodyReadTimeout            = 5 * time.Second
	controlUpstreamTimeout     = 5 * time.Second
	controlQueueTimeout        = 7 * time.Second
	assetQueueTimeout          = 2 * time.Second
	maxControlResponse         = 64 << 10
	bodySlots                  = 16
	businessSlots              = 8
	assetWaitSlots             = 8
	controlSlots               = 4
	controlResponseSlots       = 8
	recordingsPath             = "/api/v1/karaoke/account/recordings"
	recordingTicketPath        = recordingsPath + "/ticket"
	brandLogoPrefix            = "/api/v1/media/brand/logo/"
	recordingTicketTimeout     = 2 * time.Minute
	recordingTicketReadTimeout = 45 * time.Second
)

// These bounded slots are shared across proxy/verifier instances, including
// instances retiring after an ingress change. Tickets and deletion share
// this separate, bounded capacity for longer recording controls.
var recordingTicketIngressSlot = make(chan struct{}, 1)
var recordingTicketMasterSlot = make(chan struct{}, 1)

// Config must come from controlled deployment configuration, never a browser
// request. RootCAs, when provided, is a controlled trust store; certificate
// hostname and chain verification are always enabled.
type Config struct {
	// Anonymous local recovery page, with no business or account handler.
	PortalUnavailable http.Handler
	MasterOrigin      string
	PublicOrigin      string
	RootCAs           *x509.CertPool
	Peer              *PeerConfig
	// MasterEdge uses the dedicated Master gateway path instead of public
	// routes, so Nginx cannot intercept signed static requests with aliases.
	MasterEdge bool
	// RecordingControlsReady is set only by startup after the authenticated
	// recording lifecycle and its recovery paths are installed.
	RecordingControlsReady bool
}

type route struct {
	method, path string
	control      bool
}

// Deliberately excludes Admin, internal APIs and resource-byte routes. The
// latter need the separate owner/Local/Direct/Relay authorization protocol.
// Adding a route requires a review of its methods, payload and response.
var routes = [...]route{
	{http.MethodGet, "/auth", false},
	{http.MethodGet, "/auth/register", false},
	{http.MethodGet, "/auth/2fa", false},
	{http.MethodGet, "/auth/recover", false},
	{http.MethodGet, "/account", false},
	{http.MethodGet, "/api/v1/media/festival-renderer", false},
	{http.MethodGet, "/api/v1/karaoke/account/flow", false},
	{http.MethodGet, "/api/v1/karaoke/account/profile", false},
	{http.MethodGet, accountPrefix + "listening-position", false},
	{http.MethodPost, accountPrefix + "listening-position", false},
	{http.MethodPost, "/api/v1/karaoke/account/cancel", false},
	{http.MethodPost, "/api/v1/karaoke/account/verify", false},
	{http.MethodPost, "/api/v1/karaoke/account/recover", false},
	{http.MethodPost, "/api/v1/karaoke/account/reset", false},
	{http.MethodPost, "/api/v1/karaoke/account/logout-all", false},
	{http.MethodPost, "/api/v1/karaoke/account/rebind", false},
	{http.MethodPost, "/api/v1/karaoke/account/recovery-codes", false},
	{http.MethodPost, "/api/v1/media/playback-continuity-diagnostics", false},
	{http.MethodGet, "/", false},
	{http.MethodGet, "/api/v1/media", false},
	{http.MethodGet, "/api/v1/media/", false},
	{http.MethodGet, "/api/v1/media/refresh", false},
	{http.MethodGet, "/api/v1/media/music", false},
	{http.MethodGet, "/api/v1/media/video", false},
	{http.MethodGet, "/api/v1/media/music/category", false},
	{http.MethodGet, "/api/v1/media/video/category", false},
	{http.MethodGet, "/api/v1/media/catalog/categories", false},
	{http.MethodGet, "/api/v1/media/catalog/media", false},
	{http.MethodGet, "/api/v1/media/catalog/artwork", false},
	{http.MethodGet, "/api/v1/media/metadata", false},
	{http.MethodGet, "/api/v1/media/lyrics/content", false},
	{http.MethodGet, "/api/v1/media/lyrics", false},
	{http.MethodGet, "/karaoke", false},
	{http.MethodGet, "/karaoke/", false},
	{http.MethodGet, "/api/v1/karaoke/context", false},
	{http.MethodGet, "/api/v1/karaoke/lyrics", false},
	{http.MethodGet, "/api/v1/karaoke/account/captcha", false},
	{http.MethodGet, accountPrefix + "status", false},
	{http.MethodPost, accountPrefix + "status", false},
	{http.MethodGet, recordingsPath, false},
	{http.MethodPost, "/api/v1/karaoke/account/register", false},
	{http.MethodPost, "/api/v1/karaoke/account/login", false},
	{http.MethodPost, "/api/v1/karaoke/account/logout", false},
	{http.MethodPost, "/api/v1/karaoke/account/password", false},
	{http.MethodDelete, "/api/v1/karaoke/account", false},
	{http.MethodPost, "/api/v1/media/playback", false},
	{http.MethodPost, "/api/v1/media/network-observation", false},

	{http.MethodPost, "/api/v1/media/admin-handoff/authorize", false},
}

func sensitiveRoute(item route) bool {
	return item.control || item.path == "/api/v1/media/admin-handoff/authorize" || karaokeAccountRoute(item.path)
}

func requestBodyLimit(path string) int64 {
	if path == "/api/v1/media/network-observation" {
		return 16 << 10
	}
	if method := recordingControl(path); method == http.MethodDelete {
		return 0
	}
	return int64(maxRequestBody)
}

// Private operations are explicitly scoped to a generated recording ID.
// The caller must separately authenticate the user and enforce CSRF.
func recordingOperation(path string) (id, action string) {
	tail, ok := strings.CutPrefix(path, recordingsPath+"/")
	if !ok {
		return "", ""
	}
	id, action, separated := strings.Cut(tail, "/")
	if !validHex(id, 32) || separated && action == "" {
		return "", ""
	}
	return id, action
}

func recordingControl(path string) string {
	if path == recordingTicketPath {
		return http.MethodPost
	}
	id, action := recordingOperation(path)
	if id == "" {
		return ""
	}
	switch action {
	case "", "pending":
		return http.MethodDelete
	case "finalize":
		return http.MethodPost
	case "content":
		return http.MethodPut
	default:
		return ""
	}
}

func recordingRead(path string) bool {
	id, action := recordingOperation(path)
	return id != "" && (action == "stream" || action == "download")
}

func recordingControlLimit(path string) int {
	if strings.HasPrefix(path, "/api/v1/karaoke/account/captcha/") {
		return 256 << 10
	}
	if recordingControl(path) == http.MethodPut {
		return store.MaxRecordingMetadata + maxControlResponse
	}
	return maxControlResponse
}

// Only exact relative navigation and versioned logo targets are allowed.
func validNavigationResponse(path string, resp *http.Response) bool {
	if resp.StatusCode == http.StatusSeeOther && len(resp.Header.Values("Location")) == 1 && loginRedirect(path, resp.Header.Get("Location")) {
		return true
	}
	if path != "/" && path != "/api/v1/media/refresh" {
		if resp.StatusCode < 300 || resp.StatusCode >= 400 {
			return true
		}
		if resp.StatusCode != http.StatusTemporaryRedirect || !strings.HasPrefix(path, brandLogoPrefix) || !assetRoute(path) {
			return false
		}
		locations := resp.Header.Values("Location")
		if len(locations) != 1 {
			return false
		}
		version, ok := strings.CutPrefix(locations[0], path+"?v=")
		return ok && validHex(version, 16)
	}
	if resp.StatusCode >= 400 {
		return true
	}
	locations := resp.Header.Values("Location")
	if len(locations) != 1 {
		return false
	}
	if path == "/" {
		return resp.StatusCode == http.StatusTemporaryRedirect && locations[0] == "/api/v1/media"
	}
	const prefix = "/api/v1/media?ui="
	location := locations[0]
	if resp.StatusCode != http.StatusSeeOther || len(location) != len(prefix)+32 || !strings.HasPrefix(location, prefix) {
		return false
	}
	for _, c := range location[len(prefix):] {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	clear := resp.Header.Values("Clear-Site-Data")
	return len(clear) == 1 && clear[0] == `"cache"`
}

// Account operations are a separate public business surface, not Admin.
// Only the generated 128-bit lowercase captcha ID is a parameterized path.
func karaokeAccountRoute(path string) bool {
	switch path {
	case accountPrefix + "listening-position":
		return true
	case "/api/v1/karaoke/account/flow", "/api/v1/karaoke/account/profile", "/api/v1/karaoke/account/cancel", "/api/v1/karaoke/account/verify", "/api/v1/karaoke/account/recover", "/api/v1/karaoke/account/reset", "/api/v1/karaoke/account/logout-all", "/api/v1/karaoke/account/rebind", "/api/v1/karaoke/account/recovery-codes", "/api/v1/karaoke/account", "/api/v1/karaoke/account/captcha", "/api/v1/karaoke/account/status", "/api/v1/karaoke/account/register", "/api/v1/karaoke/account/login", "/api/v1/karaoke/account/logout", "/api/v1/karaoke/account/password":
		return true
	}
	const prefix = "/api/v1/karaoke/account/captcha/"
	if !strings.HasPrefix(path, prefix) || len(path) != len(prefix)+32 {
		return false
	}
	for _, ch := range path[len(prefix):] {
		if !(ch >= '0' && ch <= '9' || ch >= 'a' && ch <= 'f') {
			return false
		}
	}
	return true
}

func karaokeCredentialsRoute(path string) bool {
	return karaokeAccountRoute(path) || path == recordingsPath || recordingRead(path) || recordingControl(path) != ""
}

// These pages are rendered by the Master, including its per-response CSP
// nonce. Resource bytes and administration endpoints are deliberately absent.
func pageRoute(path string) bool {
	switch path {
	case "/auth", "/auth/register", "/auth/2fa", "/auth/recover", "/account", "/api/v1/media", "/api/v1/media/", "/api/v1/media/music", "/api/v1/media/video", "/api/v1/media/music/category", "/api/v1/media/video/category", "/api/v1/media/lyrics", "/karaoke", "/karaoke/":
		return true
	default:
		return false
	}
}

func portalDocument(path string) bool {
	switch path {
	case "/auth", "/auth/register", "/auth/recover", "/auth/2fa", "/account":
		return true
	}
	return false
}

// Only public player assets are eligible; this must never become a wildcard
// for the static tree, which also contains administrative code and templates.
var publicAssets = map[string]struct{}{
	"/media-access.js":                {},
	"/static/js/portal.js":            {},
	"/static/css/portal.css":          {},
	"/static/js/direct.js":            {},
	"/static/js/public-session.js":    {},
	"/static/js/music-progress.js":    {},
	"/static/js/music-resume.js":      {},
	"/static/js/player-layout.js":     {},
	"/static/css/music-resume.css":    {},
	"/static/js/upload-sha256.js":     {},
	"/static/festival/portal.js":      {},
	"/static/festival/render.js":      {},
	"/static/festival/worker.js":      {},
	"/static/festival/festival.css":   {},
	"/static/festival/christmas.wasm": {},
	"/static/festival/spring.wasm":    {},
	"/static/festival/ice.wasm":       {},
	"/static/festival/courtyard.wasm": {},
	"/static/festival/ice.webp":       {},
	"/static/festival/courtyard.webp": {},
	"/static/festival/manifest.json":  {},
	"/static/festival/christmas.webp": {},
	"/static/festival/spring.webp":    {},
	"/favicon.ico":                    {},
	"/static/css/player.css":          {}, "/static/css/lyrics.css": {},
	"/static/css/lyrics-window.css": {}, "/static/css/directory-globe.css": {},
	"/static/css/karaoke.css": {},
	"/static/js/player.js":    {}, "/static/js/lyrics.js": {},
	"/static/js/karaoke.js": {}, "/static/js/karaoke-audio-quality.js": {}, "/static/js/karaoke-ui.js": {},
	brandLogoPrefix + "entertainment": {}, brandLogoPrefix + "music": {}, brandLogoPrefix + "media": {},
	"/static/js/lyrics-window.js": {}, "/static/js/media-browser.js": {},
	"/static/js/business-navigation.js": {}, "/static/js/directory-globe.js": {},
	"/static/js/music-metadata.js": {}, "/static/js/network-observation.js": {},
	"/static/js/player-directory-label.js": {}, "/static/js/audio-continuous-stream.js": {},
	"/static/js/playback-continuity-diagnostics.js": {},
}

func assetRoute(path string) bool { _, ok := publicAssets[path]; return ok }

// Cache only versioned public CSS/JS, never pages or logos.
func versionedPublicAsset(r *http.Request, resp *http.Response) bool {
	if r.Method != http.MethodGet || !assetRoute(r.URL.Path) || !strings.HasPrefix(r.URL.Path, "/static/") ||
		!(strings.HasSuffix(r.URL.Path, ".css") || strings.HasSuffix(r.URL.Path, ".js") || strings.HasPrefix(r.URL.Path, "/static/festival/")) ||
		resp.StatusCode != http.StatusOK || len(resp.Header.Values("Set-Cookie")) != 0 {
		return false
	}
	mime := strings.TrimSpace(strings.Split(resp.Header.Get("Content-Type"), ";")[0])
	if strings.HasSuffix(r.URL.Path, ".wasm") && mime != "application/wasm" || strings.HasSuffix(r.URL.Path, ".webp") && mime != "image/webp" || strings.HasSuffix(r.URL.Path, ".json") && mime != "application/json" || strings.HasSuffix(r.URL.Path, ".css") && mime != "text/css" ||
		strings.HasSuffix(r.URL.Path, ".js") && mime != "text/javascript" && mime != "application/javascript" {
		return false
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(query) != 1 || len(query["v"]) != 1 || len(query.Get("v")) != 16 {
		return false
	}
	for _, c := range query.Get("v") {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// Handler fails closed without an explicitly configured peer signer and
// applied ingress generation. The Master verifier remains authoritative.
type Handler struct {
	portalUnavailable    http.Handler
	master               *url.URL
	public               *url.URL
	transport            *http.Transport
	relayTransport       *http.Transport
	ticketTransport      *http.Transport
	relays               chan struct{}
	bodies               chan struct{}
	business             chan struct{}
	assetWaiters         chan struct{}
	controls             chan struct{}
	controlResponses     chan struct{}
	seal                 func(context.Context, *http.Request, []byte, *http.Request) error
	masterEdge           bool
	recordingTicketReady bool
}

// New validates both origins. A nil Peer returns an inert handler.
func New(c Config) (*Handler, error) {
	master, err := origin(c.MasterOrigin)
	if err != nil {
		return nil, errors.New("invalid Master origin")
	}
	public, err := origin(c.PublicOrigin)
	if err != nil {
		return nil, errors.New("invalid public origin")
	}
	if c.Peer != nil && strings.EqualFold(master.Host, public.Host) {
		return nil, errors.New("Master and ingress origins must be distinct")
	}
	seal, err := peerSeal(c.Peer, master, public)
	if err != nil {
		return nil, err
	}
	var roots *x509.CertPool
	if c.RootCAs != nil {
		roots = c.RootCAs.Clone()
	}
	tr := &http.Transport{
		Proxy:                  nil, // Never inherit a proxy or destination from the environment.
		DialContext:            (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots},
		TLSHandshakeTimeout:    5 * time.Second,
		ResponseHeaderTimeout:  10 * time.Second,
		IdleConnTimeout:        30 * time.Second,
		MaxIdleConns:           12,
		MaxIdleConnsPerHost:    12,
		MaxConnsPerHost:        12,
		MaxResponseHeaderBytes: 64 << 10,
		DisableCompression:     true,
	}
	if c.Peer != nil {
		tr.DialContext = c.Peer.Signer.DialPublicIngress
	}
	relayTransport := tr.Clone()
	relayTransport.MaxConnsPerHost = 4
	relayTransport.MaxIdleConns = 4
	relayTransport.MaxIdleConnsPerHost = 4
	ticketTransport := tr.Clone()
	ticketTransport.ResponseHeaderTimeout = recordingTicketTimeout
	ticketTransport.MaxConnsPerHost = 1
	ticketTransport.MaxIdleConns = 1
	ticketTransport.MaxIdleConnsPerHost = 1
	return &Handler{master: master, public: public, transport: tr, relayTransport: relayTransport, ticketTransport: ticketTransport, portalUnavailable: c.PortalUnavailable,
		relays: make(chan struct{}, 4), bodies: make(chan struct{}, bodySlots), business: make(chan struct{}, businessSlots),
		assetWaiters: make(chan struct{}, assetWaitSlots), controls: make(chan struct{}, controlSlots), controlResponses: make(chan struct{}, controlResponseSlots),
		seal: seal, masterEdge: c.MasterEdge, recordingTicketReady: c.RecordingControlsReady}, nil
}

func origin(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Opaque != "" || u.Host == "" || u.Hostname() == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawPath != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, errors.New("invalid origin")
	}
	if strings.ContainsAny(u.Host, "\\\r\n\t ") {
		return nil, errors.New("invalid host")
	}
	port := u.Port()
	if port != "" {
		n, e := strconv.Atoi(port)
		if e != nil || n < 1 || n > 65535 {
			return nil, errors.New("invalid port")
		}
		if n == 443 {
			port = ""
		} else {
			port = strconv.Itoa(n)
		}
	} else if strings.HasSuffix(u.Host, ":") {
		return nil, errors.New("empty port")
	}
	host := strings.ToLower(u.Hostname())
	if address, e := netip.ParseAddr(host); e == nil {
		if address.Zone() != "" {
			return nil, errors.New("invalid scoped host")
		}
		host = address.Unmap().String()
	} else {
		host, err = idna.Lookup.ToASCII(host)
		if err != nil || host == "" {
			return nil, errors.New("invalid host")
		}
	}
	if port != "" {
		u.Host = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		u.Host = "[" + host + "]"
	} else {
		u.Host = host
	}
	u.Path = ""
	return u, nil
}

// CloseIdleConnections releases pooled connections after a configuration swap.
func (h *Handler) CloseIdleConnections() {
	if h != nil && h.transport != nil {
		h.transport.CloseIdleConnections()
	}
	if h != nil && h.relayTransport != nil {
		h.relayTransport.CloseIdleConnections()
	}
	if h != nil && h.ticketTransport != nil {
		h.ticketTransport.CloseIdleConnections()
	}
}

func match(r *http.Request) (route, bool) {
	if r.URL == nil || r.URL.IsAbs() || r.URL.Host != "" || r.URL.RawPath != "" || r.URL.EscapedPath() != r.URL.Path || len(r.URL.RawQuery) > maxQuery {
		return route{}, false
	}
	if _, err := url.ParseQuery(r.URL.RawQuery); err != nil {
		return route{}, false
	}
	if (r.URL.Path == "/" || r.URL.Path == "/api/v1/media/refresh") && (r.URL.RawQuery != "" || r.URL.ForceQuery) {
		return route{}, false
	}
	if method := recordingControl(r.URL.Path); method != "" {
		if r.Method == method && r.URL.RawQuery == "" && !r.URL.ForceQuery {
			return route{method: method, path: r.URL.Path, control: true}, true
		}
		return route{}, false
	}
	for _, item := range routes {
		if r.Method == item.method && r.URL.Path == item.path {
			return item, true
		}
	}
	if r.Method == http.MethodGet && assetRoute(r.URL.Path) {
		return route{method: r.Method, path: r.URL.Path}, true
	}
	if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/karaoke/account/captcha/") && karaokeAccountRoute(r.URL.Path) {
		return route{method: r.Method, path: r.URL.Path}, true
	}
	if (r.Method == http.MethodGet || r.Method == http.MethodHead) && validResourceRequest(r) {
		return route{method: r.Method, path: r.URL.Path}, true
	}
	return route{}, false
}

// Eligible identifies the narrowly reviewed public surface; callers must not
// route arbitrary storage, internal or administrative requests through it.
func Eligible(r *http.Request) bool { _, ok := match(r); return ok }

func fail(w http.ResponseWriter, code int) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.Error(w, http.StatusText(code), code)
}

// A cold browser page can request more assets than the business concurrency
// limit allows. Briefly queue allowlisted assets without adding upstream work.
func (h *Handler) waitForAssetSlot(ctx context.Context) bool {
	select {
	case h.assetWaiters <- struct{}{}:
		defer func() { <-h.assetWaiters }()
	default:
		return false
	}
	waitCtx, cancel := context.WithTimeout(ctx, assetQueueTimeout)
	defer cancel()
	select {
	case <-waitCtx.Done():
		return false
	case h.business <- struct{}{}:
		if waitCtx.Err() != nil {
			<-h.business
			return false
		}
		return true
	}
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	item, ok := match(r)
	if !ok {
		fail(w, http.StatusNotFound)
		return
	}
	if len(r.Header.Values("X-Fc-Public-Hop")) > 0 {
		fail(w, http.StatusForbidden)
		return
	}
	if h == nil || h.seal == nil {
		fail(w, http.StatusServiceUnavailable)
		return
	}
	recordingMethod := recordingControl(item.path)
	upload := recordingMethod == http.MethodPut
	longRecordingControl := recordingMethod != ""
	if recordingMethod != "" && !h.recordingTicketReady {
		fail(w, http.StatusServiceUnavailable)
		return
	}
	if longRecordingControl {
		select {
		case recordingTicketIngressSlot <- struct{}{}:
			defer func() { <-recordingTicketIngressSlot }()
		default:
			fail(w, http.StatusServiceUnavailable)
			return
		}
	}
	if _, exists := network.AuthenticatedIngressFromContext(r.Context()); exists {
		fail(w, http.StatusForbidden)
		return
	}
	if !strings.EqualFold(r.Host, h.public.Host) || !validClientHeaders(r.Header, h.public, item) {
		fail(w, http.StatusForbidden)
		return
	}
	if len(r.Header.Values(recordingFrameHeader)) != 0 {
		fail(w, http.StatusForbidden)
		return
	}
	if resourceRoute(item.path) {
		h.serveRelay(w, r)
		return
	}
	bodyLimit := requestBodyLimit(item.path)
	if upload {
		if r.Body == nil || r.ContentLength <= 0 || len(r.TransferEncoding) != 0 {
			fail(w, http.StatusBadRequest)
			return
		}
		bodyLimit = store.MaxRecordingBytes
	}
	if r.ContentLength > bodyLimit || (r.Method == http.MethodGet && r.ContentLength > 0) || recordingMethod == http.MethodDelete && (r.ContentLength != 0 || len(r.TransferEncoding) != 0) {
		fail(w, http.StatusRequestEntityTooLarge)
		return
	}
	controller := http.NewResponseController(w)
	timeout, readTimeout := requestTimeout, bodyReadTimeout
	if upload {
		timeout, readTimeout = relayReadLimit, relayReadLimit
	} else if longRecordingControl {
		timeout, readTimeout = recordingTicketTimeout, recordingTicketReadTimeout
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	var body []byte
	if upload {
		if err := controller.SetReadDeadline(time.Now().Add(readTimeout)); err != nil {
			fail(w, http.StatusServiceUnavailable)
			return
		}
		defer controller.SetReadDeadline(time.Time{})
	} else if r.Body != nil && r.Body != http.NoBody {
		// Slow uploads use their own bounded admission and cannot occupy control
		// processing slots. A read deadline bounds each admitted upload.
		bodySlotHeld := false
		if !longRecordingControl {
			select {
			case h.bodies <- struct{}{}:
				bodySlotHeld = true
			default:
				fail(w, http.StatusServiceUnavailable)
				return
			}
		}
		if err := controller.SetReadDeadline(time.Now().Add(readTimeout)); err != nil {
			if bodySlotHeld {
				<-h.bodies
			}
			fail(w, http.StatusServiceUnavailable)
			return
		}
		var err error
		body, err = io.ReadAll(io.LimitReader(r.Body, bodyLimit+1))
		_ = controller.SetReadDeadline(time.Time{})
		if bodySlotHeld {
			<-h.bodies
		}
		if err != nil {
			fail(w, http.StatusBadRequest)
			return
		}
		if int64(len(body)) > bodyLimit || (r.Method == http.MethodGet && len(body) != 0) {
			fail(w, http.StatusRequestEntityTooLarge)
			return
		}
	}
	// Limit the number of buffered control responses, including writes to slow
	// clients. This admission is separate from control processing slots.
	if sensitiveRoute(item) && !longRecordingControl {
		select {
		case h.controlResponses <- struct{}{}:
			defer func() { <-h.controlResponses }()
		default:
			fail(w, http.StatusServiceUnavailable)
			return
		}
	}
	var slots chan struct{}
	held := false
	if longRecordingControl {
		// The process-wide ticket slot already bounds the full request and
		// response, leaving ordinary business and account capacity independent.
	} else if sensitiveRoute(item) {
		slots = h.controls
		waitCtx, stopWait := context.WithTimeout(ctx, controlQueueTimeout)
		defer stopWait()
		select {
		case slots <- struct{}{}:
			held = true
		case <-waitCtx.Done():
			fail(w, http.StatusServiceUnavailable)
			return
		}
	} else {
		slots = h.business
		select {
		case slots <- struct{}{}:
			held = true
		default:
			if !assetRoute(item.path) || !h.waitForAssetSlot(ctx) {
				fail(w, http.StatusServiceUnavailable)
				return
			}
			held = true
		}
	}
	defer func() {
		if held {
			<-slots
		}
	}()
	if sensitiveRoute(item) && !karaokeAccountRoute(item.path) && !longRecordingControl {
		var stopUpstream context.CancelFunc
		ctx, stopUpstream = context.WithTimeout(ctx, controlUpstreamTimeout)
		defer stopUpstream()
	}
	target := *h.master
	target.Path, target.RawQuery = r.URL.Path, r.URL.RawQuery
	out, err := http.NewRequestWithContext(ctx, r.Method, target.String(), bytes.NewReader(body))
	if err != nil {
		fail(w, http.StatusBadGateway)
		return
	}
	// The public Host is controlled configuration, not the incoming Host. The
	// future Master verifier must authenticate it as part of ingress context.
	out.Host = h.public.Host
	for _, name := range []string{"Accept", "Accept-Language", "Content-Type", "Origin", "Sec-Fetch-Site", "Range", "If-Range", "If-None-Match", "If-Modified-Since"} {
		if assetRoute(item.path) && (name == "If-None-Match" || name == "If-Modified-Since") {
			continue // A 304 is not a complete response through this proxy.
		}
		for _, value := range r.Header.Values(name) {
			out.Header.Add(name, value)
		}
	}
	if crossOriginFetchSite(r.Header.Get("Sec-Fetch-Site")) {
		out.Header.Set(fetchModeHeader, "navigate")
		out.Header.Set(fetchDestHeader, "document")
	}
	if karaokeCredentialsRoute(item.path) || publicWrite(item.path) {
		if value := r.Header.Get("X-Karaoke-CSRF"); value != "" {
			out.Header.Set("X-Karaoke-CSRF", value)
		}
	}
	if !copyAccountCookies(r, out) {
		fail(w, http.StatusBadRequest)
		return
	}
	if upload {
		frame, err := prepareRecordingStream(out, r)
		if err != nil {
			fail(w, http.StatusServiceUnavailable)
			return
		}
		body = frame
	}
	// Sign the filtered browser context and body before contacting Master.
	if err := h.seal(ctx, out, body, r); err != nil {
		slog.Warn("public ingress signing failed")
		fail(w, http.StatusServiceUnavailable)
		return
	}
	if upload {
		stop := sendRecordingStream(ctx, out, r, controller)
		defer stop()
	}
	if h.masterEdge {
		out.URL.Path = EdgePrefix + out.URL.Path
	}
	transport := h.transport
	if longRecordingControl {
		transport = h.ticketTransport
	}
	started := time.Now()
	unavailable := func() {
		if portalDocument(item.path) && h.portalUnavailable != nil {
			h.portalUnavailable.ServeHTTP(w, r)
			return
		}
		fail(w, http.StatusBadGateway)
	}
	resp, err := transport.RoundTrip(out)
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			stage, cause, timeout := upstreamFailure(err)
			slog.Warn("public ingress upstream failed", "stage", stage, "cause", cause, "timeout", timeout, "elapsed_ms", time.Since(started).Milliseconds(), "catalog", catalogReadPath(item.path))
		}
		unavailable()
		return
	}
	defer resp.Body.Close()
	portal := portalDocument(item.path)
	if (portal || item.path == "/api/v1/media/festival-renderer") && (resp.StatusCode == 200 || portal && resp.StatusCode >= 500) {
		if len(resp.Header.Values(PortalProtocolHeader)) != 1 || resp.Header.Get(PortalProtocolHeader) != PortalProtocol {
			unavailable()
			return
		}
		w.Header().Set(PortalProtocolHeader, PortalProtocol)
	}
	// Only the validated relative redirects may be forwarded.
	if !validConnection(resp.Header) || !validNavigationResponse(item.path, resp) {
		fail(w, http.StatusBadGateway)
		return
	}
	// A page's nonce is meaningful only together with its original CSP. Never
	// serve a successful HTML response after dropping or duplicating it.
	if pageRoute(item.path) && (resp.StatusCode == http.StatusOK || portal && strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html")) && (len(resp.Header.Values("Content-Security-Policy")) != 1 || resp.Header.Get("Content-Security-Policy") == "") {
		unavailable()
		return
	}
	// A close-delimited HTTP/1 body has no framing that distinguishes a
	// complete response from a broken connection. Do not turn that ambiguity
	// into a successful downstream EOF. HTTP/2 has explicit stream framing.
	if resp.ProtoMajor == 1 && resp.ContentLength < 0 && len(resp.TransferEncoding) == 0 {
		fail(w, http.StatusBadGateway)
		return
	}
	var controlBody []byte
	if sensitiveRoute(item) {
		// Control responses are bounded. Read them completely before releasing the
		// processing slot, so slow downstream clients cannot retain it.
		limit := recordingControlLimit(item.path)
		controlBody, err = io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
		_ = resp.Body.Close()
		if held {
			<-slots
			held = false
		}
		if err != nil || len(controlBody) > limit {
			fail(w, http.StatusBadGateway)
			return
		}
	}
	if err := controller.SetWriteDeadline(time.Now().Add(requestTimeout)); err != nil {
		fail(w, http.StatusServiceUnavailable)
		return
	}
	defer controller.SetWriteDeadline(time.Time{})
	for _, name := range []string{"Content-Type", "Content-Length", "Content-Encoding", "Content-Range", "Accept-Ranges", "ETag", "Last-Modified", "Retry-After"} {
		for _, value := range resp.Header.Values(name) {
			w.Header().Add(name, value)
		}
	}
	if resp.StatusCode == 401 && (preSessionRoute(item.path) || item.path == accountPrefix+"rebind") && resp.Header.Get("X-Public-Flow-Expired") == "1" {
		w.Header().Set("X-Public-Flow-Expired", "1")
	}
	if item.path == "/api/v1/karaoke/account/login" {
		if values := resp.Header.Values("X-Captcha-Required"); len(values) == 1 && (values[0] == "0" || values[0] == "1") {
			w.Header().Set("X-Captcha-Required", values[0])
		}
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		w.Header().Set("Location", resp.Header.Get("Location"))
		if item.path == "/api/v1/media/refresh" {
			w.Header().Set("Clear-Site-Data", `"cache"`)
		}
	}
	if pageRoute(item.path) || item.path == "/media-access.js" || item.path == "/static/festival/worker.js" {
		for _, name := range []string{"Content-Security-Policy", "Permissions-Policy", "X-Frame-Options"} {
			for _, value := range resp.Header.Values(name) {
				w.Header().Add(name, value)
			}
		}
	}
	if item.path == "/karaoke/" && resp.StatusCode == http.StatusOK && strings.HasPrefix(strings.ToLower(resp.Header.Get("Content-Type")), "text/html") {
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(self), geolocation=()")
	}
	if karaokeAccountRoute(item.path) {
		loginComplete := completedLogin(item.path, resp.StatusCode, controlBody)
		for _, cookie := range resp.Cookies() {
			if (responseCookie(item.path, cookie.Name, loginComplete) || renewedCookie(item.path, out, resp.StatusCode, cookie)) && cookie.Domain == "" && cookie.Path == "/" && cookie.Secure && cookie.SameSite == http.SameSiteLaxMode && cookie.HttpOnly == (cookie.Name != "__Host-karaoke_csrf") && len(cookie.Value) <= 256 {
				http.SetCookie(w, cookie)
			}
		}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Pragma", "no-cache")
	if versionedPublicAsset(r, resp) {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		w.Header().Del("Pragma")
	}
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(resp.StatusCode)
	var responseBody io.Reader = resp.Body
	if sensitiveRoute(item) {
		responseBody = bytes.NewReader(controlBody)
	}
	copyProxyBody(w, controller, r, resp.StatusCode, responseBody, started)
}

// A peer ingress may send the body directly, outside the Gin middleware.
// Keep the direction of a failed copy without logging either URL or error.
func copyProxyBody(w http.ResponseWriter, controller *http.ResponseController, r *http.Request, status int, body io.Reader, started time.Time) {
	out := &flushWriter{w: w, controller: controller}
	n, err := io.CopyBuffer(out, readerOnly{body}, make([]byte, 32<<10))
	if err == nil {
		return
	}
	level, reason := slog.LevelWarn, "upstream_read"
	switch {
	case errors.Is(r.Context().Err(), context.Canceled):
		level, reason = slog.LevelInfo, "cancelled"
	case out.failed:
		level, reason = slog.LevelInfo, "downstream_write"
	case errors.Is(err, context.DeadlineExceeded):
		reason = "timeout"
	}
	slog.LogAttrs(r.Context(), level, "public ingress response interrupted",
		slog.String("method", r.Method), slog.Int("status", status),
		slog.Int64("response_bytes", n), slog.Bool("range_requested", r.Header.Get("Range") != ""),
		slog.Float64("duration_ms", float64(time.Since(started).Microseconds())/1000), slog.String("error_type", reason))
	// The headers are committed. Preserve net/http's stream abort.
	panic(http.ErrAbortHandler)
}

// Hide optional WriterTo methods to keep the fixed-size copy buffer and
// synchronous downstream writes in control of the stream.
type readerOnly struct{ io.Reader }

// Flush each bounded chunk so clients can consume a response before the
// upstream finishes. Writes remain synchronous and apply downstream pressure.
type flushWriter struct {
	failed     bool
	w          http.ResponseWriter
	controller *http.ResponseController
}

func (w *flushWriter) Write(p []byte) (int, error) {
	n, err := w.w.Write(p)
	if err == nil {
		err = w.controller.Flush()
	}
	w.failed = err != nil || n != len(p)
	return n, err
}

const (
	fetchModeHeader = "Sec-Fetch-Mode"
	fetchDestHeader = "Sec-Fetch-Dest"
)

func crossOriginFetchSite(site string) bool {
	return site == "same-site" || site == "cross-site"
}

func validClientHeaders(h http.Header, public *url.URL, item route) bool {
	// Bound all headers, including fields that will never be forwarded.
	size := 0
	for name, values := range h {
		if len(name) > 256 {
			return false
		}
		size += len(name)
		for _, value := range values {
			if len(value) > maxHeaderValue {
				return false
			}
			size += len(value)
			if size > 32<<10 {
				return false
			}
		}
	}
	for _, name := range []string{"Origin", "Sec-Fetch-Site", "Content-Type", "Range", "If-Range", "X-Karaoke-CSRF", "X-Media-Holder"} {
		if len(h.Values(name)) > 1 {
			return false
		}
	}
	for _, name := range []string{"Accept", "Accept-Language", "Content-Type", "Origin", "Sec-Fetch-Site", "Range", "If-Range", "If-None-Match", "If-Modified-Since", "X-Karaoke-CSRF", "X-Media-Holder"} {
		for _, value := range h.Values(name) {
			if len(value) > maxHeaderValue || strings.ContainsAny(value, "\r\n\x00") {
				return false
			}
		}
	}
	if value := h.Get("Origin"); value != "" && value != public.String() {
		return false
	}
	if site := h.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
		// Only public top-level page navigation may cross origins.
		mode, dest := h.Values(fetchModeHeader), h.Values(fetchDestHeader)
		if !crossOriginFetchSite(site) || item.method != http.MethodGet || (item.path != "/" && !pageRoute(item.path)) ||
			len(h.Values("Origin")) != 0 || len(mode) != 1 || mode[0] != "navigate" || len(dest) != 1 || dest[0] != "document" {
			return false
		}
	}
	return validConnection(h)
}

func copyAccountCookies(r, out *http.Request) bool {
	seen := map[string]bool{}
	for _, cookie := range r.Cookies() {
		if !requestCookie(r.Method, r.URL.Path, cookie.Name) {
			continue
		}
		if seen[cookie.Name] || len(cookie.Value) > 256 {
			return false
		}
		seen[cookie.Name] = true
		out.AddCookie(cookie)
	}
	return true
}

func validConnection(h http.Header) bool {
	for _, line := range h.Values("Connection") {
		for _, token := range strings.Split(line, ",") {
			token = strings.TrimSpace(strings.ToLower(token))
			if token != "close" && token != "keep-alive" {
				return false
			}
		}
	}
	return true
}

// DialFailure keeps diagnostic categories without retaining addresses or raw errors.
func DialFailure(err error) error {
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	_, cause, timedOut := upstreamFailure(err)
	return &dialFailure{cause, timedOut}
}

type dialFailure struct {
	cause    string
	timedOut bool
}

func (*dialFailure) Error() string { return "ingress connection unavailable" }

func upstreamFailure(err error) (string, string, bool) {
	var dial *dialFailure
	if errors.As(err, &dial) {
		return "dial", dial.cause, dial.timedOut
	}
	var ne net.Error
	var op *net.OpError
	var dns *net.DNSError
	var cert *tls.CertificateVerificationError
	timeout := errors.As(err, &ne) && ne.Timeout()
	switch {
	case errors.As(err, &dns):
		return "dial", "dns", timeout
	case errors.As(err, &cert):
		return "tls", "certificate", timeout
	case errors.Is(err, syscall.ECONNREFUSED):
		return "dial", "refused", timeout
	case errors.Is(err, syscall.ECONNRESET):
		return "round_trip", "reset", timeout
	case errors.Is(err, syscall.EPIPE):
		return "round_trip", "broken_pipe", timeout
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return "round_trip", "eof", timeout
	case errors.As(err, &op) && op.Op == "dial":
		return "dial", "other", timeout
	default:
		return "round_trip", "other", timeout
	}
}
