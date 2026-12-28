package sandbox

import "time"

// How long an open terminal or desktop (a screen) keeps its sandbox awake (TON-583). An open connection alone is no use of
// it. Input is, output is, and so is a program in the foreground. When the time is over the screen only lets go: the sandbox
// then sleeps by its normal rule, which saves the work first.

// ScreenLimits are the times of that rule. Each is a setting of its own.
type ScreenLimits struct {
	Idle       time.Duration // without input, output or a running program
	Unattended time.Duration // with output or a running program, after the last input
	MaxRun     time.Duration // of a run that only screens keep awake (0 = none)
}

// screenWarning is how long before the end the people in front of it are told.
const screenWarning = 2 * time.Minute

// ScreenUse is what is known about the screens of a sandbox.
type ScreenUse struct {
	Input  time.Time // the last one of anybody who may type there. A click that opened it is one, a reconnect is none
	Active time.Time // the last output, or when a program was last seen running in the foreground
	Alone  time.Time // since when nothing but screens keeps the sandbox awake
}

// ScreenEnd is when the screens let go of their sandbox.
type ScreenEnd struct {
	At    time.Time
	Final bool // no input moves it
}

// End says when the screens let go when nothing else happens.
func (l ScreenLimits) End(u ScreenUse) ScreenEnd {
	end := ScreenEnd{At: later(u.Input, u.Active).Add(l.Idle)}
	if latest := u.Input.Add(max(l.Unattended, l.Idle)); end.At.After(latest) {
		end.At = latest
	}
	if l.MaxRun > 0 && !u.Alone.IsZero() {
		if latest := u.Alone.Add(l.MaxRun); !end.At.Before(latest) {
			end.At, end.Final = latest, true
		}
	}
	return end
}

// warning is how long before the end people are told.
func (l ScreenLimits) warning() time.Duration { return min(screenWarning, l.Idle/2) }

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}
