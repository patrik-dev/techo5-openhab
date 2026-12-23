package device

import (
	"bufio"
	"fmt"
	"io"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
)

const (
	diagLines = 300
	diagTail  = 256 << 10 // of the log, where its last lines are looked for
)

// diagFact is a line at the top of the report.
type diagFact struct{ name, value string }

// diagnosis is the text for a bug report: what runs here and the end of the log, without anything that
// belongs to the household. It is shown to the owner before it goes anywhere.
func diagnosis(facts []diagFact, c config.Config, log string, now time.Time) string {
	m := newMask(c)
	var b strings.Builder
	fmt.Fprintf(&b, "techo-reloaded %s\n\n", now.Format("2006-01-02 15:04 -07:00"))
	for _, f := range facts {
		fmt.Fprintf(&b, "%-14s %s\n", f.name+":", m.text(f.value))
	}
	b.WriteString("\n--- log ---\n")
	for _, l := range strings.Split(strings.TrimSpace(log), "\n") {
		b.WriteString(m.text(strings.ToValidUTF8(l, "?")) + "\n")
	}
	return b.String()
}

// diagSettings says which parts are set up and how, by switches and counts only.
func diagSettings(c config.Config) string {
	return fmt.Sprintf("openhab=%t gemini=%t ma=%t timetree=%t cameras=%d tiles=%d stations=%d phrases=%d notify=%t "+
		"wake=%s cutoff=%g voice=%s airplay=%t/%s nearest=%t language=%s",
		c.OpenHAB.Configured(), c.Gemini.Configured(), c.MusicAssistant.Configured(), c.TimeTree.Enabled, len(c.Cameras),
		len(c.Panel.Tiles), len(c.Radio.Favorites), len(c.Announce.Phrases), c.Notify.Item != "", c.Wake.Model, c.Wake.Cutoff,
		c.Voice.Mode, c.AirPlay.Enabled, c.AirPlay.Mode, c.Nearest.Discover, c.Language)
}

// tail is the last n lines of the file at path.
func tail(path string, n int) string {
	f, err := os.Open(path)
	if err != nil {
		return "(" + "no log" + ")"
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil && st.Size() > diagTail {
		_, _ = f.Seek(-diagTail, io.SeekEnd)
	}
	var lines []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), diagTail)
	for sc.Scan() {
		lines = append(lines, sc.Text())
	}
	return strings.Join(lines[max(0, len(lines)-n):], "\n")
}

// mask replaces what must not leave the house. The same address gets the same name everywhere, so the
// report can still be followed.
type mask struct {
	words *strings.Replacer
	ips   map[string]string
}

func newMask(c config.Config) *mask {
	repl := map[string]string{}
	add := func(s, with string) {
		if s = strings.TrimSpace(s); len(s) >= 3 && repl[s] == "" {
			repl[s] = with
		}
	}
	host := func(s, with string) {
		if u, err := url.Parse(s); err == nil {
			add(u.Hostname(), with)
		}
	}
	add(c.Gemini.APIKey, "<key>")
	add(c.OpenHAB.Token, "<token>")
	add(c.API.Token, "<token>")
	add(c.MusicAssistant.Token, "<token>")
	add(c.TimeTree.Password, "<password>")
	add(c.TimeTree.Email, "<e-mail>")
	host(c.OpenHAB.URL, "<openhab>")
	host(c.MusicAssistant.URL, "<music-assistant>")
	add(c.MusicAssistant.Player, "<player>")
	for name, cam := range c.Cameras {
		add(cam.Password, "<password>")
		add(cam.User, "<user>")
		add(cam.Host, "<camera>")
		add(name, "<camera-name>")
	}
	for _, t := range c.Panel.Tiles {
		add(t.Item, "<item>")
	}
	for _, i := range c.OpenHAB.VoiceItems {
		add(i, "<item>")
	}
	add(c.Notify.Item, "<item>")
	keys := make([]string, 0, len(repl))
	for k := range repl {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return len(keys[i]) > len(keys[j]) }) // the longest first
	var pairs []string
	for _, k := range keys {
		pairs = append(pairs, k, repl[k])
	}
	return &mask{words: strings.NewReplacer(pairs...), ips: map[string]string{}}
}

var (
	diagMail = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
	diagIP   = regexp.MustCompile(`\b\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}\b`)
	diagMAC  = regexp.MustCompile(`\b[0-9A-Fa-f]{2}(?::[0-9A-Fa-f]{2}){5}\b`)
	diagIP6  = regexp.MustCompile(`\b[0-9A-Fa-f]{1,4}(?::[0-9A-Fa-f]{0,4}){3,7}\b`)
	diagURL  = regexp.MustCompile(`\b(https?|rtsp|wss?)://[^\s"'<>]+`)
	diagLong = regexp.MustCompile(`\b[A-Za-z0-9_-]{32,}\b`)
	// What people named: timers, the devices of the house, whoever plays music, stations and songs.
	diagName = regexp.MustCompile(`\b((?:name|names|device|devices|sender|station|title|artist|player|target|ssid|host|hostname)=)("(?:[^"\\]|\\.)*"|\[[^\]]*\]|\S+)`)
)

func (m *mask) text(s string) string {
	s = m.words.Replace(s)
	s = diagName.ReplaceAllString(s, "$1<…>")
	s = diagURL.ReplaceAllString(s, "$1://<…>")
	s = diagMail.ReplaceAllString(s, "<e-mail>")
	s = diagMAC.ReplaceAllString(s, "<mac>")
	s = diagIP.ReplaceAllStringFunc(s, func(a string) string {
		ip, err := netip.ParseAddr(a)
		if err != nil || ip.IsLoopback() || ip.IsUnspecified() {
			return a
		}
		if m.ips[a] == "" {
			m.ips[a] = fmt.Sprintf("<ip-%d>", len(m.ips)+1)
		}
		return m.ips[a]
	})
	s = diagIP6.ReplaceAllString(s, "<ip6>")
	return diagLong.ReplaceAllString(s, "<…>")
}
