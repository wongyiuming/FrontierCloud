package httpapi

import (
	"bytes"
	"context"
	"github.com/gin-gonic/gin"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
	sqlitestore "github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store/sqlite"
	"testing"
)

const mediaLeaseOrigin = "https://master.example"

func mediaLeaseFixture(t *testing.T, master bool) (*gin.Engine, *sqlitestore.Store, string, *Public, string) {
	t.Helper()
	router, db, dir, public := publicFixture(t, false)
	ctx := context.Background()
	plain := []byte("ID3media fixture")
	stage, err := public.media.Stage(ctx, bytes.NewReader(plain), int64(len(plain)))
	if err != nil {
		t.Fatal(err)
	}
	path, err := public.media.Publish(ctx, stage, "lease.mp3", "music/artist", "", false, 255, store.AdminAudit{})
	stage.Close()
	if err != nil {
		t.Fatal(err)
	}
	if master {
		if err := public.media.WithPromotion(ctx, "Master", func(promotion store.NodePromotion) error {
			promotion.Endpoint, promotion.Allocation = mediaLeaseOrigin, 10*store.GiB
			_, err := db.Nodes().PromoteIdentity(ctx, promotion, store.NodeAudit{})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		public.media.ConfigureCluster(db.Nodes(), db.Pool(), nil)
		if err := public.control.ConfigurePublicOrigin(mediaLeaseOrigin); err != nil {
			t.Fatal(err)
		}
		// A real peer verifier initializes and reads this state before the
		// authenticated handler runs under its held shared lease.
		if _, err := db.Nodes().(store.PublicRoutingRepository).PublicIngress(ctx); err != nil {
			t.Fatal(err)
		}
	}
	return router, db, dir, public, path
}

type admissionFaultLease struct {
	err      error
	onCommit func()
	commits  int
	released bool
}

func (l *admissionFaultLease) Commit() error {
	l.commits++
	if l.onCommit != nil {
		l.onCommit()
	}
	return l.err
}
func (l *admissionFaultLease) Release() { l.released = true }

type selectedIngressRepository struct {
	store.NodeRepository
	store.PublicRoutingRepository
	selected store.PublicIngress
}

func (r selectedIngressRepository) PublicIngress(context.Context) (store.PublicIngress, error) {
	return r.selected, nil
}
