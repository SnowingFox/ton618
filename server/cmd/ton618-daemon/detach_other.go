//go:build !unix

package main

import "errors"

func spawnDetached(string, []string, string) error {
	return errors.New("not supported on this OS")
}
