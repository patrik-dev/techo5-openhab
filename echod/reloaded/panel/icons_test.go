package panel

import "github.com/patrik-dev/techo5-openhab/echod/internal/lib/mdi"

func iconKnown(name string) bool { _, ok := mdi.Rune(name); return ok }
