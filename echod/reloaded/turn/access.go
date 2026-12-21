package turn

import (
	"context"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/openhab"
)

// VoiceAccess reads openHAB's voice permissions with c and returns the items
// the voice system may use (allowed) and, among them, those it may switch
// (writable), exactly as the daemon's prompt is built. voiceItems narrows the
// selection like config openhab.voice_items (empty: no narrowing). It only
// reads from openHAB. Used by the test list generator.
func VoiceAccess(ctx context.Context, c *openhab.Client, items []openhab.Item, voiceItems []string) (allowed map[string]openhab.Item, writable map[string]bool, err error) {
	explicit, err := c.VoicePermissions(ctx)
	if err != nil {
		return nil, nil, err
	}
	implicit := openhab.ReadWrite
	s, err := c.ImplicitPermission(ctx)
	if err != nil {
		return nil, nil, err
	}
	if s != "" {
		implicit, _ = openhab.ParsePermission(s)
	}
	perms, _ := resolvePermissions(items, explicit, implicit)
	allowed, writable, _, _ = buildItems(items, voiceItems, perms)
	return allowed, writable, nil
}
