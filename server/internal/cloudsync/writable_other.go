//go:build !unix

package cloudsync

// writable can't be asked here: a step that fails is undone.
func writable(string) error { return nil }
