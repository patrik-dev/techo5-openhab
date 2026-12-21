// Command radiocheck measures internet radio on the device beside the running TECHO5: it finds each
// named station (favorites from the configuration, if it can be read, else Radio-Browser) and plays
// it through radio.NewSource into a sink that only counts, for a number of seconds. It reports bytes
// per second, the time to the first PCM, the titles the station sent, ffmpeg's CPU and whether any
// ffmpeg is left afterwards. Nothing reaches the speaker, and no stream address is printed.
//
//	/data/local/tmp/radiocheck -seconds 20 SWR3 Deutschlandfunk#4 "Radio Bob"
//
// A station is played from its first hit; "name#N" plays the N-th hit instead.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/music"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/radio"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	cfgPath := flag.String("config", "/data/misc/techo-reloaded/config.json", "configuration with the favorite stations (optional)")
	seconds := flag.Int("seconds", 20, "how long to play each station")
	flag.Parse()
	radio.UserAgent = "techo-reloaded/" + version
	if flag.NArg() == 0 {
		fmt.Fprintln(os.Stderr, "usage: radiocheck [-seconds N] station...")
		os.Exit(2)
	}
	var favs []config.RadioStation
	if cfg, err := config.Load(*cfgPath); err == nil {
		favs = cfg.Radio.Favorites
	} else {
		fmt.Println("no configuration read: Radio-Browser only")
	}
	for _, name := range flag.Args() {
		check(name, favs, time.Duration(*seconds)*time.Second)
	}
}

// sink counts PCM and never plays it. It takes PCM at real-time pace, as the speaker does (up to
// lead ahead of a playout clock that starts at the first PCM), and adds up the time the playout
// clock ran ahead of what had arrived: the silence a listener would hear.
type sink struct {
	start time.Time
	first atomic.Int64 // ns after start
	bytes atomic.Int64
	half  atomic.Int64 // bytes from the half-time on
	mid   time.Time

	mu      sync.Mutex
	t0      time.Time     // playout start, moved on by every gap
	gaps    int           // how often audio ran out
	silence time.Duration // how long in all
}

const (
	bytesPerSec = 48000 * 2 * 2
	lead        = 2 * time.Second
)

func (s *sink) WritePCM(p []int16) error {
	now := time.Now()
	if s.first.Load() == 0 {
		s.first.Store(int64(now.Sub(s.start)))
		s.mu.Lock()
		s.t0 = now
		s.mu.Unlock()
	}
	n := int64(2 * len(p))
	before := s.bytes.Add(n) - n
	if now.After(s.mid) {
		s.half.Add(n)
	}
	s.mu.Lock()
	queued := time.Duration(float64(before) / bytesPerSec * float64(time.Second))
	played := now.Sub(s.t0)
	if played > queued+100*time.Millisecond { // ran dry: the playout clock waited for this block
		s.gaps++
		s.silence += played - queued
		s.t0 = s.t0.Add(played - queued)
		played = queued
	}
	ahead := queued - played
	s.mu.Unlock()
	if ahead > lead {
		time.Sleep(ahead - lead)
	}
	return nil
}

func (s *sink) Flush() {}

func check(name string, favs []config.RadioStation, d time.Duration) {
	pick := 1
	if i := strings.LastIndexByte(name, '#'); i > 0 {
		if n, err := strconv.Atoi(name[i+1:]); err == nil && n > 0 {
			name, pick = name[:i], n
		}
	}
	fmt.Printf("== %s (hit %d)\n", name, pick)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	t0 := time.Now()
	sts, err := radio.Find(ctx, favs, name)
	cancel()
	if err != nil {
		fmt.Printf("search: %v\n", err)
		return
	}
	fmt.Printf("search: %d hits in %.2f s\n", len(sts), time.Since(t0).Seconds())
	for i, st := range sts {
		fmt.Printf("  %d. %s (codec %q, hls %v, favorite %v)\n", i+1, st.Name, st.Codec, st.HLS, st.Favorite)
	}
	if len(sts) < pick {
		return
	}
	st := sts[pick-1]

	s := &sink{start: time.Now()}
	s.mid = s.start.Add(d / 2)
	var mu sync.Mutex
	var seen []string
	meta := func(t music.Track) {
		mu.Lock()
		defer mu.Unlock()
		line := fmt.Sprintf("%.1f s: station %q artist %q title %q", time.Since(s.start).Seconds(), t.Station, t.Artist, t.Title)
		seen = append(seen, line)
		fmt.Println("  meta", line)
	}
	ctx, cancel = context.WithTimeout(context.Background(), d)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- radio.NewSource(st).Run(ctx, s, meta) }()

	// Watch for our ffmpeg (a child of this process once the shell has exec'd it) and its CPU.
	procs := map[int]*cpu{}
	cores := map[string]bool{}
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	var runErr error
	var ended time.Time
loop:
	for {
		select {
		case runErr = <-done:
			ended = time.Now()
			break loop
		case <-tick.C:
			cores[online()] = true
			for _, pid := range children() {
				ticks, ok := cpuTicks(pid)
				if !ok {
					continue
				}
				c := procs[pid]
				if c == nil {
					c = &cpu{firstAt: time.Now(), first: ticks}
					procs[pid] = c
					fmt.Printf("  ffmpeg pid %d: %s\n", pid, ids(pid))
				}
				c.lastAt, c.last = time.Now(), ticks
			}
		}
	}
	fmt.Printf("run: returned %.2f s after the end (err %v)\n", ended.Sub(s.start.Add(d)).Seconds(), runErr)
	if f := s.first.Load(); f > 0 {
		fmt.Printf("first PCM after %.2f s\n", time.Duration(f).Seconds())
		played := d - time.Duration(f)
		fmt.Printf("bytes: %d total, %.0f B/s after the first PCM, %.0f B/s in the second half (target 192000)\n",
			s.bytes.Load(), float64(s.bytes.Load())/played.Seconds(), float64(s.half.Load())/(d/2).Seconds())
		s.mu.Lock()
		fmt.Printf("silence (audio ran dry at real-time pace): %d times, %.2f s in all\n", s.gaps, s.silence.Seconds())
		s.mu.Unlock()
	} else {
		fmt.Println("no PCM")
	}
	var cs []string
	for c := range cores {
		cs = append(cs, c)
	}
	fmt.Printf("cores online during the run: %s\n", strings.Join(cs, " | "))
	for pid, c := range procs {
		if el := c.lastAt.Sub(c.firstAt).Seconds(); el > 0 {
			fmt.Printf("ffmpeg pid %d: %.1f %% of one core over %.1f s\n", pid, float64(c.last-c.first)/100/el*100, el)
		}
	}
	time.Sleep(200 * time.Millisecond)
	left := 0
	for pid := range procs {
		if _, err := os.Stat(filepath.Join("/proc", strconv.Itoa(pid))); err == nil {
			left++
			fmt.Printf("ffmpeg pid %d still exists\n", pid)
		}
	}
	for _, pid := range children() {
		left++
		fmt.Printf("child ffmpeg %d still running\n", pid)
	}
	if left == 0 {
		fmt.Println("no ffmpeg left")
	}
}

// ids is the Uid, Gid and Groups lines of a process's status.
func ids(pid int) string {
	b, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "status"))
	if err != nil {
		return "?"
	}
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, "Uid:") || strings.HasPrefix(l, "Gid:") || strings.HasPrefix(l, "Groups:") || strings.HasPrefix(l, "VmPeak:") {
			out = append(out, strings.Join(strings.Fields(l), " "))
		}
	}
	return strings.Join(out, "; ")
}

type cpu struct {
	firstAt, lastAt time.Time
	first, last     uint64
}

// children are the processes whose parent is this one and whose name is techo5-ffmpeg.
func children() []int {
	ents, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	self := os.Getpid()
	var out []int
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		comm, ppid, ok := stat(pid)
		if ok && ppid == self && comm == "techo5-ffmpeg" {
			out = append(out, pid)
		}
	}
	return out
}

// stat returns a process's name and parent from /proc/<pid>/stat.
func stat(pid int) (string, int, bool) {
	f, ok := statFields(pid)
	if !ok {
		return "", 0, false
	}
	ppid, _ := strconv.Atoi(f.rest[1])
	return f.comm, ppid, true
}

// cpuTicks is utime+stime of a process, in clock ticks (100 per second).
func cpuTicks(pid int) (uint64, bool) {
	f, ok := statFields(pid)
	if !ok || len(f.rest) < 13 || f.comm != "techo5-ffmpeg" {
		return 0, false
	}
	u, _ := strconv.ParseUint(f.rest[11], 10, 64)
	s, _ := strconv.ParseUint(f.rest[12], 10, 64)
	return u + s, true
}

type fields struct {
	comm string
	rest []string // from the state on (field 3 is rest[0])
}

func statFields(pid int) (fields, bool) {
	b, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if err != nil {
		return fields{}, false
	}
	s := string(b)
	i, j := strings.IndexByte(s, '('), strings.LastIndexByte(s, ')')
	if i < 0 || j < i {
		return fields{}, false
	}
	rest := strings.Fields(s[j+1:])
	if len(rest) < 2 {
		return fields{}, false
	}
	return fields{comm: s[i+1 : j], rest: rest}, true
}

// online is the kernel's list of online cores (they are hotplugged under load).
func online() string {
	b, err := os.ReadFile("/sys/devices/system/cpu/online")
	if err != nil {
		return "?"
	}
	return strings.TrimSpace(string(b))
}
