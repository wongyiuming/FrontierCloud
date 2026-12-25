//go:build linux

package hostsecurity

import (
	"encoding/binary"
	"testing"
)

func nfLogAttribute(kind uint16, value []byte) []byte {
	size := len(value) + 4
	data := make([]byte, (size+3)&^3)
	binary.NativeEndian.PutUint16(data[:2], uint16(size))
	binary.NativeEndian.PutUint16(data[2:4], kind)
	copy(data[4:], value)
	return data
}

func nfLogFixture(group uint16, hook byte) []byte {
	message := []byte{2, 0, byte(group >> 8), byte(group)}
	message = append(message, nfLogAttribute(1, []byte{8, 0, hook, 0})...)
	message = append(message, nfLogAttribute(4, []byte{0, 0, 0, 7})...)
	message = append(message, nfLogAttribute(9, []byte{0x45, 0, 0, 40})...)
	result := make([]byte, 16+len(message))
	binary.NativeEndian.PutUint32(result[:4], uint32(len(result)))
	binary.NativeEndian.PutUint16(result[4:6], 0x0400)
	copy(result[16:], message)
	return result
}

func TestParseNFLogRequiresKernelIngressMetadata(t *testing.T) {
	message := nfLogFixture(55, 0)
	packets, err := ParseNFLog(message, 55)
	if err != nil || len(packets) != 1 || packets[0].InputInterface != 7 || len(packets[0].Payload) != 4 {
		t.Fatalf("valid packet: %+v %v", packets, err)
	}
	if _, err := ParseNFLog(message, 56); err == nil {
		t.Fatal("wrong group accepted")
	}
	if _, err := ParseNFLog(nfLogFixture(55, 1), 55); err == nil {
		t.Fatal("non-prerouting packet accepted")
	}
	overrun := make([]byte, 16)
	binary.NativeEndian.PutUint32(overrun[:4], uint32(len(overrun)))
	binary.NativeEndian.PutUint16(overrun[4:6], 4)
	if _, err := ParseNFLog(overrun, 55); err == nil {
		t.Fatal("dropped kernel observations were ignored")
	}
	for n := 1; n < len(message); n++ {
		if _, err := ParseNFLog(message[:n], 55); err == nil {
			t.Fatalf("truncated packet accepted at %d", n)
		}
	}
	bad := append([]byte(nil), message...)
	binary.NativeEndian.PutUint16(bad[20:22], 3)
	if _, err := ParseNFLog(bad, 55); err == nil {
		t.Fatal("malformed attribute accepted")
	}
}

func TestNFLogConfigurationUsesDedicatedGroupAndBoundedCopy(t *testing.T) {
	bind := nfLogConfiguration(55, 11, false)
	if binary.NativeEndian.Uint32(bind[:4]) != uint32(len(bind)) || binary.BigEndian.Uint16(bind[18:20]) != 55 || binary.NativeEndian.Uint16(bind[22:24]) != 1 || bind[24] != 1 {
		t.Fatal("invalid dedicated group binding")
	}
	mode := nfLogConfiguration(55, 12, true)
	if binary.NativeEndian.Uint32(mode[8:12]) != 12 || binary.NativeEndian.Uint16(mode[22:24]) != 2 || binary.BigEndian.Uint32(mode[24:28]) != 512 || mode[28] != 2 {
		t.Fatal("invalid bounded capture mode")
	}
}
