package boot

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"
)

// healthyAfter is how long reloaded runs before the boot counts as healthy: as long as TECHO5's
// boot.sh gives its own daemon.
const healthyAfter = 90 * time.Second

const (
	triesBlockSize = 512
	triesMark      = "TECHO5-TRIES "
)

// triesStore is TECHO5's count of boots in a row that never became healthy. Its initramfs adds one at
// every boot, and at five it boots no slot any more but stays in its rescue environment. TECHO5's
// boot.sh clears it once TECHO5's own daemon has stayed up, which it never does under reloaded: so the
// supervisor clears it. An empty path: the board has no such count.
type triesStore struct {
	path    string
	block   int64 // 0: a file of its own; else the 512-byte block of a partition
	healthy string
}

// clear writes the count of a healthy boot.
func (s triesStore) clear() error {
	if s.path == "" {
		return nil
	}
	if s.block == 0 {
		if _, err := os.Stat(s.path); err != nil {
			return err // not where this board's count is: nothing to clear, and nothing to make up
		}
		return writeFile(s.path, s.healthy+"\n")
	}
	return s.clearBlock()
}

// clearBlock overwrites the block, and only one that holds the count: the initramfs wrote it at this
// boot, so anything else there means that this is not the partition it should be.
func (s triesStore) clearBlock() (err error) {
	f, err := os.OpenFile(s.path, os.O_RDWR|os.O_SYNC, 0)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	off := s.block * triesBlockSize
	have := make([]byte, triesBlockSize)
	if _, err := io.ReadFull(io.NewSectionReader(f, off, triesBlockSize), have); err != nil {
		return err
	}
	if !bytes.HasPrefix(have, []byte(triesMark)) {
		return fmt.Errorf("no boot count in block %d of %s, left as it is", s.block, s.path)
	}
	b := make([]byte, triesBlockSize)
	copy(b, s.healthy+"\n")
	_, err = f.WriteAt(b, off)
	return err
}

// markHealthy clears TECHO5's count; a failure is only logged (reloaded runs all the same).
func markHealthy(o Options) {
	if o.tries.path == "" {
		return
	}
	if err := o.tries.clear(); err != nil {
		slog.Error("Aufpasser: TECHO5s Startzähler nicht zurückgesetzt", "err", err)
		return
	}
	slog.Info("Aufpasser: Start gesund, TECHO5s Startzähler zurückgesetzt")
}
