package recv

import (
	"strings"
	"testing"
)

func TestAvahiConfNoWorkstation(t *testing.T) {
	conf := AvahiConf("echo-show-media")
	for _, want := range []string{"host-name=echo-show-media\n", "publish-workstation=no\n", "publish-hinfo=no\n", "enable-reflector=no\n"} {
		if !strings.Contains(conf, want) {
			t.Errorf("conf lacks %q", want)
		}
	}
	if strings.Contains(conf, "publish-workstation=yes") {
		t.Error("announces a workstation")
	}
}

func TestMediaHost(t *testing.T) {
	if h := MediaHost("Echo Show", ""); h != "echo-show-media" {
		t.Fatalf("MediaHost = %q", h)
	}
	long := MediaHost(strings.Repeat("a", 80), "")
	if len(long) > 63 || !strings.HasSuffix(long, "-media") {
		t.Fatalf("long host = %q (%d)", long, len(long))
	}
}

func TestAvahiSpec(t *testing.T) {
	sp := AvahiSpec("/run/x/avahi-daemon.conf")
	if sp.Name != "avahi" || sp.Path != AvahiPath || sp.Receiver || len(sp.AmbientCaps) != 0 || sp.Stderr == nil {
		t.Fatalf("spec = %+v", sp)
	}
	if strings.Join(sp.Args, " ") != "-f /run/x/avahi-daemon.conf --no-rlimits" {
		t.Fatalf("args = %v", sp.Args)
	}
}
