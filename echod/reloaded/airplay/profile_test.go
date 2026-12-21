package airplay

import (
	"context"
	"encoding/binary"
	"os"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/audio"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
)

// TestProfileMASession plays a Music Assistant session through the receiver at real time for
// AIRPLAY_PROFILE seconds and reports the CPU it took (Task 11 finding D): audio as shairport-sync
// writes it (352 frames, 1408 bytes, a write), and metadata at the rate MA sent it (about 15 prsm and
// 15 pffr a second, a prgr a second). Run with -cpuprofile to see where the time goes. Skipped unless
// AIRPLAY_PROFILE is set.
func TestProfileMASession(t *testing.T) {
	secs, _ := strconv.Atoi(os.Getenv("AIRPLAY_PROFILE"))
	if secs <= 0 {
		t.Skip("AIRPLAY_PROFILE not set")
	}
	d := time.Duration(secs) * time.Second
	w := newWorld(t, Options{Enabled: true, Mode: config.AirPlayModeClassic,
		Pending: func() time.Duration { return time.Second }}, true)
	w.run()
	waitFor(t, "classic receiver", func() bool { return w.started("shairport-sync") })

	idleFrom, idleAt := cpuTime(), time.Now()
	time.Sleep(d / 4)
	idle := float64(cpuTime()-idleFrom) / float64(time.Since(idleAt))

	w.meta(item("ssnc", "pbeg", "") + item("ssnc", "snam", "Testplayer") + item("core", "minm", "Testlied"))
	pcm := tone(time.Second)
	const chunk = 352 * frameBytes
	var changes atomic.Int64
	go func() {
		for range w.r.player.Changed() {
			changes.Add(1)
		}
	}()
	from, at := cpuTime(), time.Now()
	var sent, metaSent int64
	tick := time.NewTicker(2 * time.Millisecond)
	defer tick.Stop()
	for now := range tick.C {
		el := now.Sub(at)
		if el >= d {
			break
		}
		for due := int64(el) * bytesPerSecond / int64(time.Second); sent+chunk <= due; sent += chunk {
			off := sent % int64(len(pcm)-chunk)
			off -= off % frameBytes
			w.audio2(pcm[off : off+chunk])
		}
		for due := int64(el) * 15 / int64(time.Second); metaSent < due; metaSent++ {
			s := item("ssnc", "prsm", "") + item("ssnc", "pffr", "")
			if metaSent%15 == 0 {
				s += item("ssnc", "prgr", "1000000175/1005000000/1010000000")
			}
			w.meta(s)
		}
	}
	busy := float64(cpuTime()-from) / float64(time.Since(at))
	t.Logf("CPU of one core: idle %.2f %%, playing %.2f %% (%d writes of %d bytes, %d player changes)",
		idle*100, busy*100, sent/chunk, chunk, changes.Load())
}

// BenchmarkPathPerSecond is one second of audio through the receiver as shairport-sync writes it
// (1408 bytes a write): the pump, the source, the resampler and the player, into a sink that takes
// it at once.
func BenchmarkPathPerSecond(b *testing.B) {
	w := newWorld(&testing.T{}, Options{Enabled: true}, true)
	r := w.r
	r.begin()
	pcm := tone(time.Second)
	const chunk = 352 * frameBytes
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		for off := 0; off+chunk <= len(pcm); off += chunk {
			r.deliver(ctx, pcm[off:off+chunk])
		}
	}
}

// BenchmarkConvertPerSecond is the resampler alone on one second of audio, in the same pieces.
func BenchmarkConvertPerSecond(b *testing.B) {
	pcm := tone(time.Second)
	in := make([]int16, len(pcm)/2)
	for i := range in {
		in[i] = int16(binary.LittleEndian.Uint16(pcm[2*i:]))
	}
	conv := audio.NewConverter(inRate, outRate, channels)
	out := make([]int16, 0, 4096)
	b.ResetTimer()
	for range b.N {
		for off := 0; off+704 <= len(in); off += 704 {
			out = conv.Run(in[off:off+704], out[:0])
		}
	}
}
