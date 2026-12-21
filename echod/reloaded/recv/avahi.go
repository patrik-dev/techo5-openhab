package recv

import (
	"strings"

	"github.com/patrik-dev/techo5-openhab/echod/internal/layout"
)

// AvahiPath is the image's avahi-daemon.
const AvahiPath = "/usr/sbin/avahi-daemon"

// AvahiConf announces what the receivers register and nothing of its own (TECHO5 avahi.go): no
// workstation record and no host details.
func AvahiConf(host string) string {
	return `[server]
host-name=` + host + `
use-ipv4=yes
use-ipv6=yes
ratelimit-interval-usec=1000000
ratelimit-burst=1000
[wide-area]
enable-wide-area=no
[publish]
publish-hinfo=no
publish-workstation=no
[reflector]
enable-reflector=no
[rlimits]
`
}

// MediaHost is the host name the receivers are announced from: the device name's slug with -media after
// it, one DNS label (TECHO5 avahi.go).
func MediaHost(name, mac string) string {
	host := layout.SlugOr(name, mac)
	host = strings.TrimRight(host[:min(len(host), 57)], "-")
	return host + "-media"
}

// AvahiSpec is avahi-daemon with the configuration file conf; it starts as root and drops to its own
// user by itself.
func AvahiSpec(conf string) Spec {
	return Spec{Name: "avahi", Path: AvahiPath, Args: []string{"-f", conf, "--no-rlimits"}, Stderr: LogLines("avahi", nil)}
}
