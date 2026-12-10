//go:build unix

package node

import "syscall"

// diskUsage returns used and total bytes of the filesystem holding path (0, 0 on error).
func diskUsage(path string) (used, total int64) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, 0
	}
	bsize := int64(st.Bsize)
	total = int64(st.Blocks) * bsize
	used = total - int64(st.Bfree)*bsize
	return used, total
}
