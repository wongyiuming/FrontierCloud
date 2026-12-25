package publicproxy

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Every advertised public route must reach the handler after signed ingress
// admission. Adding a route to the proxy without wiring the verifier used to
// turn otherwise valid requests into 503 responses.
func TestEveryPublicRouteReachesAdmittedHandler(t *testing.T) {
	const master = "https://master.example"
	cases := append([]route(nil), routes[:]...)
	cases = append(cases, route{method: http.MethodGet, path: "/api/v1/karaoke/account/captcha/" + strings.Repeat("a", 32)})
	recording := recordingsPath + "/" + strings.Repeat("a", 32)
	for _, path := range []string{recordingTicketPath, recording + "/finalize"} {
		cases = append(cases, route{method: http.MethodPost, path: path})
	}
	cases = append(cases, route{method: http.MethodDelete, path: recording}, route{method: http.MethodDelete, path: recording + "/pending"})
	for _, path := range []string{"/api/v1/media/stream?file_path=music%2Ftrack.mp3", "/api/v1/media/stream?resource_id=" + strings.Repeat("a", 64), "/api/v1/karaoke/stream?media=handle", recording + "/stream", recording + "/download"} {
		cases = append(cases, route{method: http.MethodGet, path: path}, route{method: http.MethodHead, path: path})
	}
	cases = append(cases, route{method: http.MethodGet, path: "/api/v1/media/cover?file_path=music%2Ftrack.mp3"})
	for path := range publicAssets {
		cases = append(cases, route{method: http.MethodGet, path: path})
	}
	for _, item := range cases {
		t.Run(item.method+" "+item.path, func(t *testing.T) {
			verifier, _, _ := fixtureVerifier(t, master)
			// Explicitly exercise the normally dormant recording controls.
			verifier.recordingTicketReady = true
			reached := false
			recorder := &testResponseRecorder{httptest.NewRecorder()}
			verifier.Wrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				reached = true
				w.WriteHeader(http.StatusNoContent)
			})).ServeHTTP(recorder, signedFixtureFor(t, master, item.method, item.path))
			if !reached || recorder.Code != http.StatusNoContent {
				t.Fatalf("route did not reach admitted handler: reached=%t status=%d", reached, recorder.Code)
			}
		})
	}
}
