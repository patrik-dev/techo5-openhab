package board

import (
	"regexp"
	"testing"
)

func TestReleaseVersion(t *testing.T) {
	line := map[string]string{
		"cronos":  "techo5 image x, daemon echod version v1.6.84 (abc)\n",
		"biscuit": "techo5-dot v1.0.113 (ff8bd2f)\n",
		"cannoli": "techo5-cannoli v1.0.113 (ff8bd2f)\n",
		"donut":   "techo5-donut v1.0.121 (ec7e97e)\n",
		"brownie": "techo5-brownie v1.0.121 (ec7e97e)\n",
	}[Name]
	m := regexp.MustCompile(ReleaseVersion).FindStringSubmatch(line)
	if m == nil || m[1] != TestedTECHO5[len(TestedTECHO5)-1] {
		t.Fatalf("%s: %q gives %v", Name, line, m)
	}
}
