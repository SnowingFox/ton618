//go:build !linux

package main

import "errors"

func hideProcess() error { return nil }

func becomeUser(int) error { return errors.New("only in a linux sandbox") }
