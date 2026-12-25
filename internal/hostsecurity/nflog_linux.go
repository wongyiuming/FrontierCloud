//go:build linux

package hostsecurity

import (
	"encoding/binary"
	"errors"
)

// NFLogPacket is the bounded IP-layer capture and host ingress interface. It
// is evidence of a packet, not proof that its source address is authentic.
type NFLogPacket struct {
	InputInterface uint32
	Payload        []byte
}

// ParseNFLog parses one datagram from a kernel NFLOG socket. The socket owner
// must separately verify the netlink sender is the kernel (port ID zero).
// Only the configured group and prerouting packets with an ingress interface
// are admitted. No packet bodies are logged or persisted by this parser.
func ParseNFLog(data []byte, group uint16) ([]NFLogPacket, error) {
	if group == 0 || len(data) > 1<<20 {
		return nil, errors.New("invalid NFLOG datagram")
	}
	var packets []NFLogPacket
	for len(data) > 0 {
		if len(data) < 16 {
			return nil, errors.New("truncated netlink header")
		}
		length := int(binary.NativeEndian.Uint32(data[:4]))
		if length < 16 || length > len(data) {
			return nil, errors.New("invalid netlink length")
		}
		kind := binary.NativeEndian.Uint16(data[4:6])
		message := data[16:length]
		if kind == 2 { // NLMSG_ERROR, including successful acknowledgements.
			if len(message) < 4 || binary.NativeEndian.Uint32(message[:4]) != 0 {
				return nil, errors.New("netlink error")
			}
		} else if kind == 4 { // NLMSG_OVERRUN: the stream lost observations.
			return nil, errors.New("netlink observation overrun")
		} else if kind == 0x0400 { // NFNL_SUBSYS_ULOG/NFULNL_MSG_PACKET.
			if len(message) < 4 || message[1] != 0 || binary.BigEndian.Uint16(message[2:4]) != group || message[0] != 2 && message[0] != 10 {
				return nil, errors.New("unexpected NFLOG group or family")
			}
			var item NFLogPacket
			hook := -1
			foundInterface := false
			attributes := message[4:]
			for len(attributes) > 0 {
				if len(attributes) < 4 {
					return nil, errors.New("truncated NFLOG attribute")
				}
				size := int(binary.NativeEndian.Uint16(attributes[:2]))
				attribute := binary.NativeEndian.Uint16(attributes[2:4]) & 0x3fff
				aligned := (size + 3) &^ 3
				if size < 4 || size > len(attributes) || aligned > len(attributes) {
					return nil, errors.New("invalid NFLOG attribute length")
				}
				value := attributes[4:size]
				switch attribute {
				case 1: // NFULA_PACKET_HDR
					if len(value) != 4 || hook != -1 {
						return nil, errors.New("invalid NFLOG packet header")
					}
					hook = int(value[2])
				case 4: // NFULA_IFINDEX_INDEV
					if len(value) != 4 || foundInterface {
						return nil, errors.New("invalid NFLOG interface")
					}
					foundInterface = true
					item.InputInterface = binary.BigEndian.Uint32(value)
				case 9: // NFULA_PAYLOAD
					if len(value) == 0 || len(value) > 512 || item.Payload != nil {
						return nil, errors.New("invalid NFLOG payload")
					}
					item.Payload = append([]byte(nil), value...)
				}
				attributes = attributes[aligned:]
			}
			if hook != 0 || item.InputInterface == 0 || item.Payload == nil {
				return nil, errors.New("NFLOG packet lacks ingress evidence")
			}
			if message[0] == 2 && item.Payload[0]>>4 != 4 || message[0] == 10 && item.Payload[0]>>4 != 6 {
				return nil, errors.New("NFLOG family mismatch")
			}
			packets = append(packets, item)
			if len(packets) > 128 {
				return nil, errors.New("too many NFLOG packets")
			}
		} else if kind != 1 && kind != 3 { // NLMSG_NOOP / NLMSG_DONE.
			return nil, errors.New("unexpected netlink message")
		}
		aligned := (length + 3) &^ 3
		if aligned > len(data) {
			return nil, errors.New("truncated netlink alignment")
		}
		data = data[aligned:]
	}
	return packets, nil
}
