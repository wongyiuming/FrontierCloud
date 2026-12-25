package stun

import (
	"net"
	"net/netip"
	"time"
)

// exchange is owned by the serial UDP receive loop. Credentials originate in
// authenticated signalling. At most one return transaction is active per probe.
type exchange struct {
	nodeUser, browserUser         string
	nodePassword, browserPassword string
	expires                       time.Time
	tieBreaker                    uint64
	peer                          netip.AddrPort
	tx                            [12]byte
	challenge                     []byte
	complete                      bool
}

func (e *exchange) receive(packet []byte, from netip.AddrPort, now time.Time) (answer, challenge []byte, verified bool) {
	if e.complete || !now.Before(e.expires) || !from.IsValid() || from.Port() == 0 {
		return nil, nil, false
	}
	if len(e.challenge) != 0 && authenticatedReply(packet, from, e.peer, e.tx, e.browserPassword) {
		e.complete = true
		e.nodePassword, e.browserPassword = "", ""
		e.challenge = nil
		return nil, nil, true
	}
	answer = answerCheck(packet, net.UDPAddrFromAddrPort(from), e.nodeUser+":"+e.browserUser, e.nodePassword)
	if answer == nil || (e.peer.IsValid() && from != e.peer) {
		return answer, nil, false
	}
	if len(e.challenge) == 0 {
		e.challenge, e.tx = returnCheck(e.browserUser+":"+e.nodeUser, e.browserPassword, e.tieBreaker)
		e.peer = from
	}
	return answer, e.challenge, false
}
