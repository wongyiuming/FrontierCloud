package stun

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"net/netip"
	"strings"
	"sync"
	"time"
)

type Receipt struct {
	ProbeID, Relationship string
	Source                netip.AddrPort
	Observed              time.Time
}

type Probes struct {
	mu      sync.Mutex
	active  map[string]*exchange
	owners  map[string]string
	results chan Receipt
}

func NewProbes() *Probes {
	return &Probes{active: make(map[string]*exchange), owners: make(map[string]string), results: make(chan Receipt, 16)}
}

func (p *Probes) Results() <-chan Receipt { return p.results }

// NewICECredentials creates the responder's one-use ICE username fragment and password.
func NewICECredentials() (string, string) {
	var material [32]byte
	rand.Read(material[:])
	return base64.RawStdEncoding.EncodeToString(material[:8]), base64.RawStdEncoding.EncodeToString(material[8:])
}

func (p *Probes) Prepare(id, relationship, nodeUser, nodePassword, browserUser, browserPassword string) error {
	if len(id) != 64 || len(relationship) != 32 || !validICEText(nodeUser, 4, 128) || !validICEText(browserUser, 4, 128) || !validICEText(nodePassword, 22, 256) || !validICEText(browserPassword, 22, 256) {
		return errors.New("invalid ICE probe credentials")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	for key, e := range p.active {
		if !now.Before(e.expires) {
			delete(p.active, key)
			delete(p.owners, key)
		}
	}
	if len(p.active) >= 16 || p.active[id] != nil {
		return errors.New("ICE probe admission unavailable")
	}
	var tie [8]byte
	rand.Read(tie[:])
	p.active[id] = &exchange{nodeUser: nodeUser, nodePassword: nodePassword, browserUser: browserUser, browserPassword: browserPassword, expires: now.Add(3 * time.Second), tieBreaker: binary.BigEndian.Uint64(tie[:])}
	p.owners[id] = relationship
	return nil
}

func validICEText(value string, min, max int) bool {
	return len(value) >= min && len(value) <= max && strings.Trim(value, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789+/") == ""
}

func (p *Probes) receive(packet []byte, from netip.AddrPort, now time.Time) ([]byte, []byte) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for id, e := range p.active {
		reply, challenge, ok := e.receive(packet, from, now)
		if ok {
			select {
			case p.results <- Receipt{id, p.owners[id], from, now}:
			default: // diagnostic saturation must never block the UDP loop
			}
			delete(p.active, id)
			delete(p.owners, id)
			return nil, nil
		}
		if reply != nil {
			return reply, challenge
		}
	}
	return nil, nil
}
