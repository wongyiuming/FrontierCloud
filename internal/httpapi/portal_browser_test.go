package httpapi

import (
	"bufio"
	"context"
	"crypto/rand"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/wongyiuming/frontiercloud/internal/admin"
	"github.com/wongyiuming/frontiercloud/internal/karaoke"
	"github.com/wongyiuming/frontiercloud/internal/network"
	"github.com/wongyiuming/frontiercloud/internal/node"
	"github.com/wongyiuming/frontiercloud/internal/sitecontrol"
	"github.com/wongyiuming/frontiercloud/internal/store"
)

// TestPortalInChromium uses the actual HTTP stack and a disposable database.
// Feed synthetic fixture answers to the test runner over a private pipe only.
// No browser endpoint, generated credential or screenshot can expose the answers.
func TestPortalInChromium(t *testing.T) {
	if os.Getenv("FC_PORTAL_BROWSER") != "1" {
		t.Skip("set FC_PORTAL_BROWSER=1 with disposable Redis and Playwright")
	}
	opts, err := redis.ParseURL(os.Getenv("FRONTIERCLOUD_TEST_REDIS_URL"))
	if err != nil {
		t.Fatal("configure a disposable test Redis instance")
	}
	client := redis.NewClient(opts)
	t.Cleanup(func() { client.Close() })
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	const origin = "https://master.test"
	router, db, dir, public, master := clusterFixture(t, origin, &clusterHTTP{routers: map[string]*gin.Engine{}}, false)
	if _, err := master.Promote(ctx, "Master", origin, 10*store.GiB, store.NodeAudit{}); err != nil {
		t.Fatal(err)
	}
	public.settings.AdminOrigin = origin
	public.settings.PublicOrigin = origin
	cfg := public.settings
	key := rand.Text()
	if err = os.WriteFile(filepath.Join(cfg.SecretsDirectory, "admin_key"), []byte(key), 0600); err != nil {
		t.Fatal(err)
	}
	identity, err := node.Initialize(ctx, db.Nodes(), cfg.SecretsDirectory)
	if err != nil {
		t.Fatal(err)
	}
	auth, err := admin.New(cfg, admin.NewRedisCache(client), db.Admin())
	if err != nil {
		t.Fatal(err)
	}
	management, err := RegisterAdmin(router, cfg, auth, public, identity)
	if err != nil {
		t.Fatal(err)
	}
	RegisterAdminNodes(router, management, master)
	RegisterOperational(router, management)
	site, err := sitecontrol.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { site.Close() })
	RegisterSiteAdmin(router, management, site)
	resolver, err := network.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	RegisterKaraokeAccounts(router, karaoke.New(db.Karaoke(), db.Nodes(), karaoke.NewRedisCache(client)), public, management, resolver)
	if os.Getenv("FC_PORTAL_SCENARIO") == "deletion-pending" {
		// Simulate an imported account with a charge but no live recording.
		if _, err := db.Database().ExecContext(ctx, `CREATE TRIGGER fixture_usage AFTER INSERT ON karaoke_users
			BEGIN UPDATE karaoke_users SET used_bytes=4096 WHERE user_id=NEW.user_id; END`); err != nil {
			t.Fatal(err)
		}
	}
	testHost := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.RemoteAddr = "192.0.2.179:54321"
		router.ServeHTTP(w, r)
	}))
	defer testHost.Close()

	ingress := store.PublicIngress{NodeID: strings.Repeat("a", 32), PublicOrigin: "https://entry.test", Generation: 9}
	endpoint := karaokeIngressProxy(t, router, &relayFixtureCurrent{value: ingress}, ingress)
	entryHost := httptest.NewTLSServer(endpoint)
	defer entryHost.Close()
	run := exec.CommandContext(ctx, "node", "tests/portal_browser.mjs", testHost.Listener.Addr().String(), entryHost.Listener.Addr().String())
	run.Dir = "../.."
	run.Stderr = os.Stderr
	in, err := run.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := run.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := run.Start(); err != nil {
		t.Fatal(err)
	}
	if _, err = fmt.Fprintln(in, key); err != nil {
		t.Error(err)
	}
	valid := regexp.MustCompile("^[A-Za-z0-9_-]{16,32}$")
	scan := bufio.NewScanner(out)
	for scan.Scan() {
		if !valid.MatchString(scan.Text()) {
			t.Error("invalid challenge request")
			cancel()
			break
		}
		answer, err := client.Get(ctx, "karaoke:v3:captcha:"+scan.Text()+":image").Result()
		if err != nil {
			t.Error("fixture challenge unavailable")
			cancel()
			break
		}
		if _, err = fmt.Fprintln(in, answer); err != nil {
			t.Error(err)
			break
		}
	}
	if err := scan.Err(); err != nil {
		t.Error(err)
	}
	if err := run.Wait(); err != nil {
		t.Fatal(err)
	}
}
