//go:build !darwin && !linux

package oldagent

import "errors"

func processes() ([]process, error) { return nil, errors.New("not supported on this system") }

func lookup(int) (process, bool) { return process{}, false }
