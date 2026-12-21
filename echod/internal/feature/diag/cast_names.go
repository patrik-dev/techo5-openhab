//go:build !dot && !spot

package diag

import "github.com/patrik-dev/techo5-openhab/echod/internal/feature/cast"

// castNames is the names phones have given when casting here.
func castNames() []string { return cast.Get().SeenNames() }
