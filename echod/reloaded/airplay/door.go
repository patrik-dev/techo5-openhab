package airplay

// Herkunft: TECHO5 internal/feature/streaming/airplay2_door.go (airplay2Door, Stand fefb1019): the same
// commands; the jump file is checked strictly before anything runs (P6-R3), and failures are returned.

import (
	"errors"
	"io"
	"os"
	"regexp"
	"strings"
)

// TECHO5's firewall makes AirPlay 2's rules at boot in a chain of their own (TECHO5-AP2: the session on
// 7000, PTP's 319 and 320, and ports above 1023 from a sender that reached 7000 lately), but leaves the
// chain out of the way. The receiver puts it in the way only while the AirPlay 2 receiver runs (door),
// where the firewall says (the jump file: the Show's Wi-Fi chain), for IPv4 and IPv6 alike.

// DefaultJumpFile is where TECHO5's firewall says the jump goes: "<chain> <position>[ -i <ifname>]".
const DefaultJumpFile = "/run/techo5-airplay2-jump"

const doorChain = "TECHO5-AP2"

// doorTools are the two programs, IPv4 and IPv6.
var doorTools = []string{"iptables-legacy", "ip6tables-legacy"}

var (
	errNoJump  = errors.New("airplay: no jump file")
	errOddJump = errors.New("airplay: jump file not as the firewall writes it")

	jumpChainRE = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]{0,27}$`)
	jumpPosRE   = regexp.MustCompile(`^[1-9][0-9]?$`)
	jumpIfRE    = regexp.MustCompile(`^[a-z0-9]{1,15}$`)
)

// jumpMost is the most a jump file may hold: "<28> <2> -i <15>" and a line break, with room.
const jumpMost = 128

// door puts the chain in the way (open) or takes it out, for IPv4 and IPv6 alike, with exactly TECHO5's
// commands through run (iptables as root, -w to wait for the tables' lock): open checks with -C and
// inserts with -I only where the jump is missing; closing deletes with -D until that fails, at most four
// times, should it have been put in twice. A jump file missing (errNoJump) or not exactly a chain, a
// position 1–99 and at most "-i <ifname>" runs nothing.
func door(open bool, run func(tool string, args ...string) error, jumpFile string) error {
	chain, pos, match, err := readJump(jumpFile)
	if err != nil {
		return err
	}
	rule := append(append([]string{chain}, match...), "-j", doorChain)
	var errs []error
	for _, tool := range doorTools {
		if open {
			if run(tool, append([]string{"-w", "-C"}, rule...)...) == nil {
				continue
			}
			ins := append(append([]string{"-w", "-I", chain, pos}, match...), "-j", doorChain)
			if err := run(tool, ins...); err != nil {
				errs = append(errs, errors.New(tool+": insert failed"))
			}
			continue
		}
		for range 4 {
			if run(tool, append([]string{"-w", "-D"}, rule...)...) != nil {
				break
			}
		}
		// A -D that failed for another reason than the rule being gone (the lock, a timeout) looks
		// the same: the door counts as shut only once -C says the rule is not there (exit status 1).
		if err := run(tool, append([]string{"-w", "-C"}, rule...)...); err == nil {
			errs = append(errs, errors.New(tool+": still open"))
		} else if !noRule(err) {
			errs = append(errs, errors.New(tool+": could not check"))
		}
	}
	return errors.Join(errs...)
}

// noRule is whether err is iptables -C saying the rule is not there: exit status 1. Anything else
// (it could not run, timed out, another status) is not proof the rule is gone.
func noRule(err error) bool {
	var ec interface{ ExitCode() int }
	return errors.As(err, &ec) && ec.ExitCode() == 1
}

// readJump reads and checks the jump file.
func readJump(path string) (chain, pos string, match []string, err error) {
	f, err := os.Open(path)
	if err != nil {
		return "", "", nil, errNoJump
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, jumpMost+1))
	if err != nil || len(b) > jumpMost {
		return "", "", nil, errOddJump
	}
	s := strings.TrimSpace(string(b))
	if strings.ContainsAny(s, "\r\n") {
		return "", "", nil, errOddJump
	}
	fields := strings.Split(s, " ")
	switch {
	case len(fields) != 2 && len(fields) != 4,
		!jumpChainRE.MatchString(fields[0]),
		len(fields) < 2 || !jumpPosRE.MatchString(fields[1]):
		return "", "", nil, errOddJump
	}
	if len(fields) == 4 {
		if fields[2] != "-i" || !jumpIfRE.MatchString(fields[3]) {
			return "", "", nil, errOddJump
		}
		match = fields[2:]
	}
	return fields[0], fields[1], match, nil
}
