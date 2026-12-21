package openhab

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// Permission is what openHAB's voice system may do with an item, as set in
// the permission parameter of the item's voiceSystem metadata. The values are
// ordered by what they allow, so the smaller of two is the more restrictive.
type Permission int

const (
	NoAccess Permission = iota
	ReadOnly
	ReadWrite
)

var permissionNames = [...]string{NoAccess: "NO_ACCESS", ReadOnly: "READ_ONLY", ReadWrite: "READ_WRITE"}

func (p Permission) String() string {
	if p < 0 || int(p) >= len(permissionNames) {
		return fmt.Sprintf("Permission(%d)", int(p))
	}
	return permissionNames[p]
}

// ParsePermission reads a permission value (case and surrounding space
// ignored). An unknown value yields NoAccess and false.
func ParsePermission(s string) (Permission, bool) {
	s = strings.ToUpper(strings.TrimSpace(s))
	for i, n := range permissionNames {
		if s == n {
			return Permission(i), true
		}
	}
	return NoAccess, false
}

// VoicePermissions returns the explicit voice permission of every item that
// has voiceSystem metadata: its permission parameter if that is a valid
// permission, else the metadata value if that is one, else what was written
// there (the parameter, else the value, maybe ""), which fails ParsePermission
// and so must be taken as NO_ACCESS.
func (c *Client) VoicePermissions(ctx context.Context) (map[string]string, error) {
	data, err := c.do(ctx, http.MethodGet, "/rest/items", "recursive=false&metadata=voiceSystem&fields=name,metadata", "", "", "application/json")
	if err != nil {
		return nil, err
	}
	var wire []struct {
		Name     string `json:"name"`
		Metadata map[string]struct {
			Value  string         `json:"value"`
			Config map[string]any `json:"config"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return nil, fmt.Errorf("openhab: bad metadata response: %w", err)
	}
	perms := map[string]string{}
	for _, w := range wire {
		md, ok := w.Metadata["voiceSystem"]
		if !ok || w.Name == "" {
			continue
		}
		raw := ""
		if v, has := md.Config["permission"]; has && v != nil {
			raw = fmt.Sprint(v)
		}
		if p, valid := ParsePermission(raw); valid {
			perms[w.Name] = p.String()
		} else if p, valid := ParsePermission(md.Value); valid {
			perms[w.Name] = p.String()
		} else if raw != "" {
			perms[w.Name] = raw
		} else {
			perms[w.Name] = md.Value
		}
	}
	return perms, nil
}

// ImplicitPermission returns the voice system's implicitItemPermission, the
// permission of items without an explicit one, or "" when it is not set
// (openHAB then uses READ_WRITE).
func (c *Client) ImplicitPermission(ctx context.Context) (string, error) {
	data, err := c.do(ctx, http.MethodGet, "/rest/services/org.openhab.voice/config", "", "", "", "application/json")
	if err != nil {
		return "", err
	}
	var cfg map[string]any
	if err := json.Unmarshal(data, &cfg); err != nil {
		return "", fmt.Errorf("openhab: bad voice config response: %w", err)
	}
	switch v := cfg["implicitItemPermission"].(type) {
	case nil:
		return "", nil
	case string:
		return v, nil
	default:
		return fmt.Sprint(v), nil
	}
}
