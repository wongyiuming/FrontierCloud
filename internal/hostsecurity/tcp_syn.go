package hostsecurity

import (
	"encoding/binary"
	"net/netip"
)

// ipTransport accepts a bounded capture when its complete transport header is
// present. It rejects fragments rather than assuming an incomplete datagram's
// provenance or destination.
func ipTransport(packet []byte, protocol byte, minimum int) (source, destination netip.Addr, captured []byte, wireLength int, ok bool) {
	if len(packet) == 0 {
		return
	}
	switch packet[0] >> 4 {
	case 4:
		if len(packet) < 20 {
			return
		}
		header := int(packet[0]&15) * 4
		total := int(binary.BigEndian.Uint16(packet[2:4]))
		if header < 20 || total < header+minimum || len(packet) < header+minimum || packet[9] != protocol || binary.BigEndian.Uint16(packet[6:8])&0x3fff != 0 {
			return
		}
		source, _ = netip.AddrFromSlice(packet[12:16])
		destination, _ = netip.AddrFromSlice(packet[16:20])
		captured, wireLength = packet[header:min(total, len(packet))], total-header
	case 6:
		if len(packet) < 40 {
			return
		}
		wireEnd := 40 + int(binary.BigEndian.Uint16(packet[4:6]))
		if wireEnd < 40+minimum || len(packet) < 40+minimum {
			return
		}
		end := min(wireEnd, len(packet))
		source, _ = netip.AddrFromSlice(packet[8:24])
		destination, _ = netip.AddrFromSlice(packet[24:40])
		next, offset := packet[6], 40
		for next == 0 || next == 43 || next == 60 {
			if offset+2 > end {
				return netip.Addr{}, netip.Addr{}, nil, 0, false
			}
			length := (int(packet[offset+1]) + 1) * 8
			if offset+length > end {
				return netip.Addr{}, netip.Addr{}, nil, 0, false
			}
			next, offset = packet[offset], offset+length
		}
		if next != protocol || offset+minimum > end {
			return netip.Addr{}, netip.Addr{}, nil, 0, false
		}
		captured, wireLength = packet[offset:end], wireEnd-offset
	default:
		return
	}
	if !source.IsValid() || !destination.IsValid() || source.IsUnspecified() || source.IsMulticast() || destination.IsUnspecified() || destination.IsMulticast() {
		return netip.Addr{}, netip.Addr{}, nil, 0, false
	}
	return source.Unmap(), destination.Unmap(), captured, wireLength, true
}

// ParseInitialSYN extracts a TCP attempt from a host-observed IP packet. The
// parser alone does not establish a trustworthy source or impose a ban.
func ParseInitialSYN(packet []byte) (TCPAttempt, bool) {
	source, destination, transport, _, ok := ipTransport(packet, 6, 20)
	if !ok || int(transport[12]>>4)*4 < 20 || int(transport[12]>>4)*4 > len(transport) || transport[13]&0x3f != 0x02 {
		return TCPAttempt{}, false
	}
	sourcePort, destinationPort := binary.BigEndian.Uint16(transport[:2]), binary.BigEndian.Uint16(transport[2:4])
	if sourcePort == 0 || destinationPort == 0 {
		return TCPAttempt{}, false
	}
	return TCPAttempt{Source: netip.AddrPortFrom(source, sourcePort), Destination: netip.AddrPortFrom(destination, destinationPort), Sequence: binary.BigEndian.Uint32(transport[4:8])}, true
}

// UDPProbe is an unverified datagram observation. A source address in a UDP
// datagram can be forged and must never by itself authorize an IP ban.
type UDPProbe struct {
	Source      netip.AddrPort
	Destination netip.AddrPort
}

func ParseUnverifiedUDP(packet []byte) (UDPProbe, bool) {
	source, destination, transport, wireLength, ok := ipTransport(packet, 17, 8)
	if !ok {
		return UDPProbe{}, false
	}
	sourcePort, destinationPort := binary.BigEndian.Uint16(transport[:2]), binary.BigEndian.Uint16(transport[2:4])
	length := int(binary.BigEndian.Uint16(transport[4:6]))
	if destinationPort == 0 || length < 8 || length > wireLength {
		return UDPProbe{}, false
	}
	return UDPProbe{Source: netip.AddrPortFrom(source, sourcePort), Destination: netip.AddrPortFrom(destination, destinationPort)}, true
}
