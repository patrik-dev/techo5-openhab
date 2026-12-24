package update

import "syscall"

const ubifs = 0x24051905

// freeSpace is how much a program may take in dir. The Dot 5 keeps its data on UBIFS, which compresses but
// tells its free space as if nothing could be: a program of 38 MB takes 18 there (measured). Counting half
// as much again stays well below that; a disk full all the same ends the download without harm.
func freeSpace(dir string) (uint64, error) {
	var s syscall.Statfs_t
	if err := syscall.Statfs(dir, &s); err != nil {
		return 0, err
	}
	free := s.Bavail * uint64(s.Bsize)
	if s.Type == ubifs {
		free += free / 2
	}
	return free, nil
}
