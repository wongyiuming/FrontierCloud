package media

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"strings"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/protocol"
	"github.com/wongyiuming/FrontierCloud-Gin-Plain/internal/store"
)

// ProbeVerifiedPlain performs a bounded synthetic read through the same index
// and verified chunk reader used by the owner data handler. It never examines
// user objects or establishes authorization for a browser request.
func (s *Service) ProbeVerifiedPlain(ctx context.Context) error {
	if s == nil {
		return store.ErrNodeState
	}
	free, err := s.acquirePlainRead(ctx)
	if err != nil {
		return err
	}
	defer free()
	f, err := os.CreateTemp("", "frontiercloud-plain-probe-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	data := protocol.PlainProbeFixture()
	if _, err := f.Write(data); err != nil {
		return err
	}
	sum := sha256.Sum256(data)
	// Use a separate ephemeral cache so a large user-object index build cannot
	// hold the probe behind its build lock or evict real object proofs.
	probe := &Service{}
	index, err := probe.verifiedPlainIndex(ctx, f, strings.Repeat("0", 64), hex.EncodeToString(sum[:]), int64(len(data)))
	if err != nil {
		return err
	}
	reader := &verifiedPlainReader{ctx: ctx, file: f, index: index, loaded: -1}
	if _, err = reader.Seek(plainChunkBytes-4, io.SeekStart); err != nil {
		return err
	}
	result := make([]byte, 12)
	if _, err = io.ReadFull(reader, result); err != nil || !bytes.Equal(result, data[plainChunkBytes-4:plainChunkBytes+8]) {
		return store.ErrNodeState
	}
	if _, err = f.WriteAt([]byte("X"), plainChunkBytes+1); err != nil {
		return err
	}
	changed := &verifiedPlainReader{ctx: ctx, file: f, index: index, loaded: -1}
	if _, err = changed.Seek(plainChunkBytes+1, io.SeekStart); err != nil {
		return err
	}
	if n, err := changed.Read(result); n != 0 || !errors.Is(err, store.ErrNodeState) {
		return store.ErrNodeState
	}
	return nil
}
