package stun

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/binary"
	"hash/crc32"
	"net"
	"net/netip"
)

// authenticatedCheck accepts a bounded ICE Binding request for one specific
// credential pair. Return reachability still requires a separate transaction.
func authenticatedCheck(packet []byte, username, password string) bool {
	return username != "" && authenticatedBinding(packet, 1, username, password)
}

// authenticatedReply binds the signed success response to the observed source
// socket and the transaction ID chosen by the node for its outgoing check.
func authenticatedReply(packet []byte, from, expected netip.AddrPort, transaction [12]byte, password string) bool {
	return expected.IsValid() && expected.Port() != 0 && from == expected && len(packet) >= 20 &&
		hmac.Equal(packet[8:20], transaction[:]) && authenticatedBinding(packet, 0x0101, "", password)
}

func authenticatedBinding(packet []byte, messageType uint16, username, password string) bool {
	if password == "" || len(packet) < 52 || len(packet) > 512 ||
		len(packet)%4 != 0 || binary.BigEndian.Uint16(packet) != messageType ||
		int(binary.BigEndian.Uint16(packet[2:])) != len(packet)-20 || binary.BigEndian.Uint32(packet[4:]) != cookie {
		return false
	}
	matched := messageType == 0x0101
	for offset := 20; offset < len(packet); {
		kind := binary.BigEndian.Uint16(packet[offset:])
		size := int(binary.BigEndian.Uint16(packet[offset+2:]))
		end := offset + 4 + size
		if end > len(packet) {
			return false
		}
		switch kind {
		case 0x0006: // USERNAME
			if matched || string(packet[offset+4:end]) != username {
				return false
			}
			matched = true
		case 0x0008: // MESSAGE-INTEGRITY, followed only by FINGERPRINT
			if !matched || size != sha1.Size || end+8 != len(packet) ||
				binary.BigEndian.Uint32(packet[end:]) != 0x80280004 ||
				binary.BigEndian.Uint32(packet[end+4:]) != crc32.ChecksumIEEE(packet[:end])^0x5354554e {
				return false
			}
			var header [20]byte
			copy(header[:], packet)
			binary.BigEndian.PutUint16(header[2:], uint16(end-20))
			mac := hmac.New(sha1.New, []byte(password))
			mac.Write(header[:])
			mac.Write(packet[20:offset])
			return hmac.Equal(mac.Sum(nil), packet[offset+4:end])
		case 0x8028:
			return false
		}
		offset = (end + 3) &^ 3
	}
	return false
}

func appendAttribute(packet []byte, kind uint16, value []byte) []byte {
	packet = binary.BigEndian.AppendUint16(packet, kind)
	packet = binary.BigEndian.AppendUint16(packet, uint16(len(value)))
	packet = append(packet, value...)
	for len(packet)%4 != 0 {
		packet = append(packet, 0)
	}
	return packet
}

func signBinding(packet []byte, password string) []byte {
	binary.BigEndian.PutUint16(packet[2:], uint16(len(packet)-20+24))
	mac := hmac.New(sha1.New, []byte(password))
	mac.Write(packet)
	packet = appendAttribute(packet, 0x0008, mac.Sum(nil))
	binary.BigEndian.PutUint16(packet[2:], uint16(len(packet)-20+8))
	sum := crc32.ChecksumIEEE(packet) ^ 0x5354554e
	return appendAttribute(packet, 0x8028, binary.BigEndian.AppendUint32(nil, sum))
}

// returnCheck builds a controlled agent's ordinary connectivity check. The
// username is remote-ufrag:local-ufrag, and the password is the remote ICE pwd.
func returnCheck(username, password string, tieBreaker uint64) ([]byte, [12]byte) {
	var transaction [12]byte
	if len(username) == 0 || len(username) > 384 || password == "" {
		return nil, transaction
	}
	rand.Read(transaction[:])
	packet := make([]byte, 20)
	binary.BigEndian.PutUint16(packet, 1)
	binary.BigEndian.PutUint32(packet[4:], cookie)
	copy(packet[8:], transaction[:])
	packet = appendAttribute(packet, 0x0006, []byte(username))
	packet = appendAttribute(packet, 0x0024, binary.BigEndian.AppendUint32(nil, 0x6e0001ff))
	packet = appendAttribute(packet, 0x8029, binary.BigEndian.AppendUint64(nil, tieBreaker))
	return signBinding(packet, password), transaction
}

// answerCheck uses only the source supplied by ReadFromUDP in the mapped
// address. Reflecting a signed answer does not itself verify return reachability.
func answerCheck(packet []byte, remote *net.UDPAddr, username, password string) []byte {
	if !authenticatedCheck(packet, username, password) {
		return nil
	}
	return mappedResponse(packet, remote, password)
}
