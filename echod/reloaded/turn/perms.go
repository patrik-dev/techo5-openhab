package turn

import (
	"context"
	"errors"
	"log/slog"
	"sort"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/openhab"
)

// permsRetry is how long a turn waits before it reads unreadable voice
// permissions again (Warm reads them anyway).
const permsRetry = time.Minute

// resolvePermissions resolves every item's voice permission the way openHAB
// does: the item's own value; otherwise its parent groups, layer by layer from
// the closest, where the first layer that has an explicit value decides and,
// within it, the most restrictive value wins; otherwise implicit. An invalid
// explicit value counts as NO_ACCESS; bad lists the items that carry one.
// explicit holds an entry for every item with voiceSystem metadata.
func resolvePermissions(items []openhab.Item, explicit map[string]string, implicit openhab.Permission) (map[string]openhab.Permission, []string) {
	exp := make(map[string]openhab.Permission, len(explicit))
	var bad []string
	for name, v := range explicit {
		p, ok := openhab.ParsePermission(v)
		if !ok {
			bad = append(bad, name)
		}
		exp[name] = p
	}
	sort.Strings(bad)
	parents := make(map[string][]string, len(items))
	for _, it := range items {
		parents[it.Name] = it.Groups
	}
	out := make(map[string]openhab.Permission, len(items))
	for _, it := range items {
		out[it.Name] = resolveOne(it.Name, parents, exp, implicit)
	}
	return out, bad
}

func resolveOne(name string, parents map[string][]string, exp map[string]openhab.Permission, implicit openhab.Permission) openhab.Permission {
	if p, ok := exp[name]; ok {
		return p
	}
	seen := map[string]bool{name: true}
	layer := parents[name]
	for len(layer) > 0 {
		found, best := false, openhab.ReadWrite
		var next []string
		for _, g := range layer {
			if seen[g] {
				continue
			}
			seen[g] = true
			if p, ok := exp[g]; ok {
				found, best = true, min(best, p)
			}
			next = append(next, parents[g]...)
		}
		if found {
			return best
		}
		layer = next
	}
	return implicit
}

// readPermissions reads and resolves the voice permissions of items. ok is
// false when they could not be read: then every item keeps at most the
// permission it last had, capped at READ_ONLY (an item never resolved before
// gets NO_ACCESS), so nothing is writable until they can be read again.
func (r *Runner) readPermissions(ctx context.Context, items []openhab.Item) (perms map[string]openhab.Permission, ok bool) {
	explicit, err := await(ctx, r.house.VoicePermissions)
	var implicit openhab.Permission
	if err == nil {
		implicit, err = r.implicitPermission(ctx)
	}
	if err != nil {
		slog.Warn("turn: voice permissions unreadable, nothing is writable", "err", err)
		r.itemsMu.Lock()
		prev := r.perms
		r.itemsMu.Unlock()
		perms = make(map[string]openhab.Permission, len(items))
		for _, it := range items {
			perms[it.Name] = min(prev[it.Name], openhab.ReadOnly)
		}
		return perms, false
	}
	perms, bad := resolvePermissions(items, explicit, implicit)
	if len(bad) > 0 {
		slog.Warn("turn: voiceSystem metadata without a valid permission, treated as NO_ACCESS", "count", len(bad))
	}
	return perms, true
}

// implicitPermission reads openHAB's implicitItemPermission. A setting that
// is not set means READ_WRITE (openHAB's default). When openHAB will not tell
// (refused, not found, garbled) the value last read stays in use. If it was
// never read, a refused token (401/403) gives READ_ONLY, warned on every
// load, since openHAB may well be set stricter than its default; any other
// answer gives READ_WRITE (logged once). openHAB being unreachable is no
// answer about it and is returned as an error.
func (r *Runner) implicitPermission(ctx context.Context) (openhab.Permission, error) {
	s, err := await(ctx, r.house.ImplicitPermission)
	if err != nil {
		if errors.Is(err, openhab.ErrUnreachable) || ctx.Err() != nil {
			return openhab.NoAccess, err
		}
		if r.implicitRead {
			return r.implicitLast, nil
		}
		if errors.Is(err, openhab.ErrUnauthorized) {
			slog.Warn("turn: implicitItemPermission refused and never read, using READ_ONLY", "err", err)
			return openhab.ReadOnly, nil
		}
		if !r.implicitWarned {
			r.implicitWarned = true
			slog.Warn("turn: implicitItemPermission unreadable, using READ_WRITE", "err", err)
		}
		return openhab.ReadWrite, nil
	}
	p := openhab.ReadWrite
	if s != "" {
		var ok bool
		if p, ok = openhab.ParsePermission(s); !ok {
			slog.Warn("turn: invalid implicitItemPermission, treated as NO_ACCESS", "value", s)
		}
	}
	r.implicitLast, r.implicitRead = p, true
	return p, nil
}

// logPermissionCounts logs how many labelled non-Group items have each
// permission, and how many are listed for the model.
func logPermissionCounts(items []openhab.Item, perms map[string]openhab.Permission, listed int, ok bool) {
	var n [3]int
	for _, it := range items {
		if listable(it) {
			if p := perms[it.Name]; p >= 0 && int(p) < len(n) {
				n[p]++
			}
		}
	}
	slog.Info("turn: voice permissions", "read_write", n[openhab.ReadWrite], "read_only", n[openhab.ReadOnly],
		"no_access", n[openhab.NoAccess], "listed", listed, "readable", ok)
}
