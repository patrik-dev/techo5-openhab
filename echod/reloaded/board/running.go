//go:build !donut

package board

// Running is the board this is, given what the TECHO5 code here takes it for, and whether this build is
// for it.
func Running(known string) (name string, ok bool) { return known, known == Name }
