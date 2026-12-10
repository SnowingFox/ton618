//go:build !unix

package node

// diskUsage is not measured on non-unix hosts.
func diskUsage(string) (used, total int64) { return 0, 0 }
