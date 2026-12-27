// Package security enforces durable IP policy. Redis is deliberately not a
// second source of truth: indexed database lookups also work after Redis loss.
package security

import (
	"context"
	"crypto/rand"
 "encoding/json"
 "sync/atomic"
 "sync"
 "github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/portpolicy"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/logsafe"
	"io"
	"log/slog"
	randv2 "math/rand/v2"
 "maps"
	"net/netip"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/config"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/filelease"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/network"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

type Service struct {
 portMu sync.RWMutex
 ports portpolicy.Rules
	settings   config.Config
	repository store.SecurityRepository
	selfStatusPath string
 selfIPs atomic.Pointer[map[netip.Addr]bool]
 exempt     []netip.Prefix
	root       *os.Root
}

func New(settings config.Config, repo store.SecurityRepository) (*Service, error) {
	s := &Service{settings: settings, repository: repo, selfStatusPath: os.Getenv("HOST_SECURITY_STATUS_FILE")}
	for _, raw := range settings.SecurityExemptNetworks {
		prefix, err := netip.ParsePrefix(strings.TrimSpace(raw))
		if err != nil {
			return nil, fmt.Errorf("invalid SECURITY_EXEMPT_NETWORKS: %w", err)
		}
		s.exempt = append(s.exempt, prefix.Masked())
	}
	root, err := openPolicyRoot(settings.DataRoot)
	if err != nil {
		return nil, err
	}
	s.ports,err=portpolicy.Read(root,portFile)
 if err!=nil{root.Close();return nil,err}
 s.root = root
	return s, nil
}
func openPolicyRoot(directory string) (*os.Root, error) {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, err
	}
	if err := root.Mkdir(".ip-security", 0755); err != nil && !errors.Is(err, os.ErrExist) {
		root.Close()
		return nil, err
	}
	info, err := root.Lstat(".ip-security")
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		root.Close()
		return nil, errors.New("unsafe IP security directory")
	}
	if err := root.Chmod(".ip-security", info.Mode().Perm()|0o055); err != nil {
		root.Close()
		return nil, err
	}
	return root, nil
}

func (s *Service) Close() error { return s.root.Close() }

// PublishedHostPolicy returns the same snapshot consumed by the local edge.
// A pending generation or a concurrent publish is retried by the follower.
func (s *Service) PublishedHostPolicy(ctx context.Context) (string, int64, error) {
	generation, published, err := s.repository.EdgeProjection(ctx)
	if err != nil || generation != published {
		return "", 0, errors.New("IP policy publication pending")
	}
	file, err := s.root.Open(".ip-security/active-bans.tsv")
	if err != nil {
		return "", 0, err
	}
	defer file.Close()
	const limit = 1 << 20
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return "", 0, errors.New("invalid IP policy file")
	}
	raw, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || len(raw) > limit {
		return "", 0, errors.New("IP policy read failed")
	}
	after, acknowledged, err := s.repository.EdgeProjection(ctx)
	if err != nil || after != generation || acknowledged != generation {
		return "", 0, errors.New("IP policy changed during read")
	}
	combined,err:=portpolicy.Join(string(raw),s.PortRules())
 return combined,generation,err
}
// Read the host monitor volume, which is mounted read-only in the web service.
func (s *Service) refreshSelfIPs() bool {
    if s.selfStatusPath == "" { return false }
    raw, err := os.ReadFile(s.selfStatusPath)
    if err != nil { return false }
    return s.applySelfIPs(raw, time.Now())
}

// PublishInitial waits for the host address snapshot when the monitor is
// configured. Startup must not export an existing ban against the host itself.
func (s *Service) PublishInitial(ctx context.Context) error {
    if s.selfStatusPath != "" {
        retry := time.NewTicker(250*time.Millisecond)
        defer retry.Stop()
        for {
            s.refreshSelfIPs()
            if s.selfIPs.Load()!=nil {break}
            select {
            case <-ctx.Done(): return fmt.Errorf("waiting for host IP whitelist at %s: %w",s.selfStatusPath,ctx.Err())
            case <-retry.C:
            }
        }
    }
    return s.Publish(ctx,true)
}

func (s *Service) applySelfIPs(raw []byte, now time.Time) bool {
    var report struct {
        Checked time.Time `json:"checked_at"`
        State string `json:"state"`
        IPs []string `json:"self_ips"`
    }
    if json.Unmarshal(raw,&report)!=nil || report.Checked.After(now) || now.Sub(report.Checked)>30*time.Second || report.State!="healthy" || len(report.IPs)==0 { return false }
    next:=make(map[netip.Addr]bool,len(report.IPs))
    for _, ip:=range report.IPs {
        addr,err:=netip.ParseAddr(ip)
        if err!=nil || addr.Zone()!="" || !addr.Unmap().IsGlobalUnicast() { return false }
        next[addr.Unmap()]=true
    }
    prev:=s.selfIPs.Load()
    if prev!=nil && maps.Equal(*prev,next) {return false}
    s.selfIPs.Store(&next)
    return true
}
func (s *Service) Exempt(ip string) bool {
	address, err := netip.ParseAddr(ip)
	if err != nil {
		return false
	}
	if own:=s.selfIPs.Load(); own!=nil && (*own)[address.Unmap()] { return true }
 for _, prefix := range s.exempt {
		if prefix.Contains(address) {
			return true
		}
	}
	return false
}
func (s *Service) Block(ctx context.Context, ip string) (*store.IPBan, error) {
	if s.Exempt(ip) {
		return nil, nil
	}
	return s.repository.IPBlock(ctx, ip)
}

// InvalidAPILimit returns zero when route misses cannot trigger a ban.
// Only the business router installs this middleware. Its HTTPS edge serves
// port 443 and terminates TLS before Web, independent of request headers.
func (s *Service) InvalidAPILimit() int {
	if s.settings.TLSEnabled {
		return 0
	}
	return s.settings.SecurityInvalidLimit
}

func (s *Service) Invalid(ctx context.Context, ip, method, path, ua string, audit store.AdminAudit) error {
	limit := s.InvalidAPILimit()
	if limit == 0 || s.Exempt(ip) {
		return nil
	}
	_, err := s.repository.RecordInvalidAPI(ctx, ip, method, path, ua, limit, s.settings.SecurityInvalidWindow, audit)
	return err
}

// InvalidPort records an independently classified TCP attempt. The caller is
// responsible for authenticating its host sensor and suppressing retransmits.
// A claimed UDP source is never accepted through this method.
func (s *Service) InvalidPort(ctx context.Context, raw string, port uint16, audit store.AdminAudit) (int, error) {
	ip, err := network.Normalize(raw)
	if err != nil || port == 0 {
		return 0, store.ErrPolicy
	}
	if s.Exempt(ip) || s.portExempt(ip,"tcp",port) {
		return 0, nil
	}
	repo, ok := s.repository.(store.InvalidPortRepository)
	if !ok {
		return 0, store.ErrPolicy
	}
	count, err := repo.RecordInvalidPort(ctx, ip, port, s.settings.SecurityInvalidWindow, audit)
	if err != nil {
		return count, err
	}
	if count > 1 {
		// The durable decision has committed. A publish failure is retried by
		// the existing publisher; reporting it as a failed event could double
		// count the same already-committed attempt on caller retry.
		if err := s.Publish(ctx, false); err != nil {
			slog.Error("IP edge policy publication deferred", "error_type", logsafe.ErrorType(err))
		}
	}
	return count, nil
}
// RecordUDPObservation stores an audit sample only. Reporter identity is
// supplied by the authenticated control channel.
func (s *Service) RecordUDPObservation(ctx context.Context, source netip.Addr, port uint16, reporter string) error {
	if !source.IsValid() || source.Zone() != "" || port == 0 {
		return store.ErrPolicy
	}
	ip := source.Unmap().String()
	if s.Exempt(ip) || s.portExempt(ip,"udp",port) {
		return nil
	}
	repo, ok := s.repository.(store.UnverifiedUDPRepository)
	if !ok {
		return store.ErrPolicy
	}
	return repo.RecordUnverifiedUDPPort(ctx, ip, port, reporter, store.AdminAudit{SourceSummary: "node-control"})
}

func (s *Service) Policy(ctx context.Context, raw, action, note string, audit store.AdminAudit) (*store.IPBan, string, error) {
	ip, err := network.Normalize(raw)
	if err != nil {
		return nil, "", err
	}
	if action=="whitelist_remove" && s.Exempt(ip) {return nil, ip, store.ErrPolicy}
 note = strings.TrimSpace(note)
	if action == "reban" || action == "permanent_ban" {
		if note == "" || len([]rune(note)) > 255 || s.Exempt(ip) {
			return nil, ip, store.ErrPolicy
		}
	}
	if len([]rune(note)) > 255 {
		note = string([]rune(note)[:255])
	}
	ban, err := s.repository.SetIPPolicy(ctx, ip, action, note, audit)
	if err != nil {
		return nil, ip, err
	}
	// Commit is authoritative even if edge publication must be retried. Backend
	// enforcement remains live; the periodic publisher repairs the projection.
	if err := s.Publish(ctx, false); err != nil {
		slog.Error("IP edge policy publication deferred", "error_type", logsafe.ErrorType(err))
	}
	return ban, ip, nil
}

var ipFragment = regexp.MustCompile(`^[0-9a-f:.]+$`)

func FilterIP(value, mode string) (string, error) {
	if mode != "exact" && mode != "fuzzy" {
		return "", store.ErrPolicy
	}
	value = strings.TrimSpace(value)
	if value == "" {
		return "", nil
	}
	if mode == "exact" {
		return network.Normalize(value)
	}
	value = strings.ToLower(value)
	if len(value) < 3 || len(value) > 45 || !ipFragment.MatchString(value) {
		return "", store.ErrPolicy
	}
	return value, nil
}
func (s *Service) Summary(ctx context.Context, f store.SecurityFilter) (store.SecuritySummary, store.SecurityFilter, error) {
	ip, err := FilterIP(f.IP, f.MatchMode)
	if err != nil {
		return store.SecuritySummary{}, f, err
	}
	f.IP = ip
	f.Window = s.settings.SecurityInvalidWindow
	if f.MatchMode == "fuzzy" {
		f.PageSize = min(50, f.PageSize)
	}
	value, err := s.repository.SecuritySummary(ctx, f)
	return value, f, err
}
func (s *Service) Publish(ctx context.Context, force bool) error {
	if info, err := s.root.Lstat(".ip-security/publisher.lock"); err == nil && !info.Mode().IsRegular() {
		return errors.New("unsafe policy publisher lease")
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	f, err := s.root.OpenFile(".ip-security/publisher.lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	release, err := filelease.Acquire(ctx, f, true)
	if err != nil {
		return err
	}
	defer release()
	generation, published, err := s.repository.EdgeProjection(ctx)
	if err != nil {
		return err
	}
	if info, err := s.root.Lstat(".ip-security/active-bans.tsv"); errors.Is(err, os.ErrNotExist) {
		force = true
	} else if err != nil {
		return err
	} else if !info.Mode().IsRegular() {
		return errors.New("unsafe edge snapshot")
	}
	if !force && generation == published {
		return nil
	}
	bans, generation, err := s.repository.EdgeBans(ctx)
	if err != nil {
		return err
	}
	sort.Slice(bans, func(i, j int) bool {
		a, _ := netip.ParseAddr(bans[i].IP)
		b, _ := netip.ParseAddr(bans[j].IP)
		return a.Compare(b) < 0
	})
	var content strings.Builder
	content.WriteString("# frontiercloud-ip-security-v1\n")
	for _, ban := range bans {
		ip, err := network.Normalize(ban.IP)
		if err != nil {
			return err
		}
		if s.Exempt(ip) {
			continue
		}
		expiry := ban.ExpiresAt.Unix()
		if ban.Permanent {
			expiry = 0
		}
		fmt.Fprintf(&content, "%s\t%d\n", ip, expiry)
	}
	if err := writePolicySnapshot(s.root, content.String()); err != nil {
		return err
	}
	return s.repository.AcknowledgeEdge(ctx, generation)
}

func writePolicySnapshot(root *os.Root, snapshot string) error {
 return writePolicyFile(root,".ip-security/active-bans.tsv",snapshot)
}
func writePolicyFile(root *os.Root,dest,snapshot string) error {
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		return err
	}
	name := ".ip-security/.snapshot-" + hex.EncodeToString(random) + ".tmp"
	f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	defer root.Remove(name)
	_, err = f.WriteString(snapshot)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := root.Rename(name, dest); err != nil {
		return err
	}
	if err := syncEdgeDirectory(root); err != nil {
		return err
	}
	return nil
}

// RunPolicyReplica publishes only snapshots authenticated by the paired Master.
// A failed fetch leaves the previous complete file available to local consumers.
func RunPolicyReplica(ctx context.Context, directory string, fetch func(context.Context, string) (string, int64, error)) {
	// Spread periodic requests from nodes started together across the Master's bounded receiver.
	var previous string
	var degraded bool
	for ctx.Err() == nil {
		snapshot, _, err := fetch(ctx, previous)
		if err == nil && snapshot != previous {
			var root *os.Root
			root, err = openPolicyRoot(directory)
			if err == nil {
				err = installReplica(root, snapshot)
				root.Close()
			}
			if err == nil {
				previous = snapshot
			} else {
				// A partial two-file install cannot authorize a conditional
				// fetch, even if the master reverts to the earlier rules.
				previous = ""
			}
		}
		if err != nil && !degraded && ctx.Err() == nil {
			slog.Warn("Storage host IP policy sync unavailable", "error_type", logsafe.ErrorType(err))
		} else if err == nil && degraded {
			slog.Info("Storage host IP policy sync recovered")
		}
		degraded = err != nil
		delay := 9*time.Second + randv2.N(2*time.Second)
		select {
		case <-ctx.Done():
		case <-time.After(delay):
		}
	}
}
func (s *Service) Run(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
    refreshProjection := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			attempt, cancel := context.WithTimeout(ctx, 5*time.Second)
			refreshProjection = s.refreshSelfIPs() || refreshProjection
   err := s.Publish(attempt, refreshProjection)
            if err == nil { refreshProjection = false }
			cancel()
			if err != nil && ctx.Err() == nil {
				slog.Error("IP edge policy refresh failed", "error_type", logsafe.ErrorType(err))
			}
		}
	}
}
func (s *Service) Ready(ctx context.Context) error {
	generation, published, err := s.repository.EdgeProjection(ctx)
	if err != nil {
		return err
	}
	if generation != published {
		return errors.New("IP edge policy is pending publication")
	}
	info, err := s.root.Lstat(".ip-security/active-bans.tsv")
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("IP edge snapshot is unsafe")
	}
	return nil
}
