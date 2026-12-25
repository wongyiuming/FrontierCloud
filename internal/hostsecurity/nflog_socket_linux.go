//go:build linux

package hostsecurity

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// nfLogConfiguration builds a bounded-copy group bind or copy-mode request.
// It does not bind or unbind global address-family handlers.
func nfLogConfiguration(group uint16, sequence uint32, mode bool) []byte {
	value := []byte{1} // NFULNL_CFG_CMD_BIND
	attribute := uint16(1)
	if mode {
		value = []byte{0, 0, 2, 0, 2, 0} // 512-byte range, NFULNL_COPY_PACKET.
		attribute = 2
	}
	attributeLength := 4 + len(value)
	aligned := (attributeLength + 3) &^ 3
	message := make([]byte, 20+aligned)
	binary.NativeEndian.PutUint32(message[:4], uint32(len(message)))
	binary.NativeEndian.PutUint16(message[4:6], 0x0401) // ULOG/CONFIG.
	binary.NativeEndian.PutUint16(message[6:8], unix.NLM_F_REQUEST|unix.NLM_F_ACK)
	binary.NativeEndian.PutUint32(message[8:12], sequence)
	message[16] = unix.AF_UNSPEC
	binary.BigEndian.PutUint16(message[18:20], group)
	binary.NativeEndian.PutUint16(message[20:22], uint16(attributeLength))
	binary.NativeEndian.PutUint16(message[22:24], attribute)
	copy(message[24:], value)
	return message
}

func nfLogReceive(fd int, buffer []byte) ([]byte, error) {
	n, source, err := unix.Recvfrom(fd, buffer, 0)
	if err != nil {
		return nil, err
	}
	address, ok := source.(*unix.SockaddrNetlink)
	if !ok || address.Pid != 0 {
		return nil, errors.New("NFLOG message did not originate from the kernel")
	}
	if n == len(buffer) {
		return nil, errors.New("NFLOG receive buffer may be truncated")
	}
	return buffer[:n], nil
}

func nfLogConfigure(ctx context.Context, fd int, group uint16, sequence uint32, mode bool) error {
	if err := unix.Sendto(fd, nfLogConfiguration(group, sequence, mode), 0, &unix.SockaddrNetlink{Family: unix.AF_NETLINK}); err != nil {
		return err
	}
	buffer := make([]byte, 4096)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		data, err := nfLogReceive(fd, buffer)
		if errors.Is(err, unix.EAGAIN) || errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return err
		}
		messages, err := syscall.ParseNetlinkMessage(data)
		if err != nil || len(messages) != 1 || messages[0].Header.Type != unix.NLMSG_ERROR || messages[0].Header.Seq != sequence || len(messages[0].Data) < 4 {
			return errors.New("invalid NFLOG configuration acknowledgement")
		}
		code := int32(binary.NativeEndian.Uint32(messages[0].Data[:4]))
		if code != 0 {
			if code > 0 {
				return errors.New("invalid NFLOG acknowledgement error")
			}
			return syscall.Errno(-code)
		}
		return nil
	}
}

// ConsumeNFLog subscribes to a dedicated group until cancellation or any
// packet loss. It never installs firewall rules; the caller must use an
// isolated group and make enforcement unavailable when this function fails.
func ConsumeNFLog(ctx context.Context, group uint16, consume func(NFLogPacket) error) error {
	return consumeNFLog(ctx, group, nil, consume)
}

func consumeNFLog(ctx context.Context, group uint16, ready func(), consume func(NFLogPacket) error) error {
	if ctx == nil || group == 0 || consume == nil {
		return errors.New("invalid NFLOG configuration")
	}
	fd, err := unix.Socket(unix.AF_NETLINK, unix.SOCK_RAW|unix.SOCK_CLOEXEC, unix.NETLINK_NETFILTER)
	if err != nil {
		return fmt.Errorf("open NFLOG socket: %w", err)
	}
	defer unix.Close(fd)
	if err = unix.Bind(fd, &unix.SockaddrNetlink{Family: unix.AF_NETLINK}); err != nil {
		return fmt.Errorf("bind NFLOG socket: %w", err)
	}
	if err = unix.SetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_RCVBUF, 1<<20); err != nil {
		return fmt.Errorf("configure NFLOG buffer: %w", err)
	}
	if err = unix.SetsockoptTimeval(fd, unix.SOL_SOCKET, unix.SO_RCVTIMEO, &unix.Timeval{Usec: 250000}); err != nil {
		return fmt.Errorf("configure NFLOG timeout: %w", err)
	}
	configure, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	for sequence := uint32(1); sequence <= 2; sequence++ {
		if err = nfLogConfigure(configure, fd, group, sequence, sequence == 2); err != nil {
			return fmt.Errorf("configure NFLOG group: %w", err)
		}
	}
	if ready != nil {
		ready()
	}
	buffer := make([]byte, 128<<10)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		data, err := nfLogReceive(fd, buffer)
		if errors.Is(err, unix.EAGAIN) || errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return fmt.Errorf("receive NFLOG: %w", err)
		}
		packets, err := ParseNFLog(data, group)
		if err != nil {
			return err
		}
		for _, packet := range packets {
			if err = consume(packet); err != nil {
				return err
			}
		}
	}
}
