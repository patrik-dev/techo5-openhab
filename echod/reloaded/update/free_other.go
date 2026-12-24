//go:build !linux

package update

func freeSpace(string) (uint64, error) { return 1 << 40, nil }
