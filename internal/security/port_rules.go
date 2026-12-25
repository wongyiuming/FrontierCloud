package security

import (
	"context"
	"errors"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/portpolicy"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
	"net/netip"
	"os"
	"slices"
	"strings"
)

const portFile = ".ip-security/" + portpolicy.File

func (s *Service) PortRules() portpolicy.Rules {
	s.portMu.RLock()
	defer s.portMu.RUnlock()
	return slices.Clone(s.ports)
}
func (s *Service) portExempt(ip, proto string, port uint16) bool {
	s.portMu.RLock()
	defer s.portMu.RUnlock()
	return s.ports.Matches(ip, proto, port)
}

func (s *Service) SetPortRule(ctx context.Context, r portpolicy.Rule, remove bool, audit store.AdminAudit) error {
	a, e := netip.ParseAddr(strings.TrimSpace(r.IP))
	if e != nil || a.Is4In6() || a.Zone() != "" {
		return store.ErrPolicy
	}
	r.IP = a.String()
	if !r.Valid() {
		return store.ErrPolicy
	}
	s.portMu.Lock()
	defer s.portMu.Unlock()
	i := slices.Index(s.ports, r)
	if (i >= 0) != remove {
		return nil
	}
	next := slices.Clone(s.ports)
	if remove {
		next = slices.Delete(next, i, i+1)
	} else {
		next = append(next, r)
	}
	if !next.Valid() {
		return store.ErrPolicy
	}
	logger, ok := s.repository.(interface {
		AppendAudit(context.Context, store.AdminAudit) error
	})
	if !ok {
		return errors.New("audit unavailable")
	}
	audit.TargetCount = 1
	audit.SourceSummary = portpolicy.Rules{r}.JSON()
	audit.Result = "pending"
	if err := logger.AppendAudit(ctx, audit); err != nil {
		return err
	}
	err := writePolicyFile(s.root, portFile, next.JSON())
	if err != nil {
		audit.Result = "failed"
		return errors.Join(err, logger.AppendAudit(ctx, audit))
	}
	s.ports = next
	audit.Result = "success"
	return logger.AppendAudit(ctx, audit)
}

func installReplica(root *os.Root, snapshot string) error {
	bans, rs, err := portpolicy.Split(snapshot)
	if err != nil {
		return err
	}
	if err = writePolicySnapshot(root, bans); err != nil {
		return err
	}
	return writePolicyFile(root, portFile, rs.JSON())
}
