package main

import (
	"context"
	"errors"
	"math"

	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// The terminal of the agent in a sandbox (sandbox.AgentTerminals).

func (n cloudNodes) terminalOf(nodeID string) node.PTYRuntime {
	if n.hub == nil {
		return nil
	}
	rt, ok := n.hub.GetNode(nodeID)
	if !ok {
		return nil
	}
	p, ok := rt.(node.PTYRuntime)
	if !ok || !p.SupportsPTY() {
		return nil
	}
	return p
}

func (n cloudNodes) HasTerminal(nodeID string) bool { return n.terminalOf(nodeID) != nil }

func (n cloudNodes) StartTerminal(ctx context.Context, nodeID string, spec sandbox.PTYSpec) (sandbox.PTYSession, error) {
	p := n.terminalOf(nodeID)
	if p == nil {
		return nil, errors.New("the sandbox's agent is not connected. Try again in a moment")
	}
	s, err := p.StartPTY(ctx, node.PTYSpec{Cwd: spec.Cwd, Cols: ptySize(spec.Cols), Rows: ptySize(spec.Rows), Env: map[string]string{"LANG": "C.UTF-8"},
		IdleTimeout: node.MaxPTYIdleTimeout, KeepWhileRunning: true}) // the server says when nobody uses it (sandbox.Screen)
	if err != nil {
		return nil, err
	}
	a := &agentTerminal{s: s, events: make(chan sandbox.PTYEvent)}
	go func() {
		defer close(a.events)
		for ev := range s.Events() {
			a.events <- sandbox.PTYEvent(ev)
		}
	}()
	return a, nil
}

func ptySize(n uint32) uint16 { return uint16(min(n, math.MaxUint16)) }

type agentTerminal struct {
	s      node.PTYSession
	events chan sandbox.PTYEvent
}

func (a *agentTerminal) PID() uint32                                  { return a.s.PID() }
func (a *agentTerminal) Events() <-chan sandbox.PTYEvent              { return a.events }
func (a *agentTerminal) Err() error                                   { return a.s.Err() }
func (a *agentTerminal) Write(ctx context.Context, data []byte) error { return a.s.Write(ctx, data) }
func (a *agentTerminal) Signal(ctx context.Context, sig string) error { return a.s.Signal(ctx, sig) }
func (a *agentTerminal) Close() error                                 { return a.s.Close() }
func (a *agentTerminal) Resize(ctx context.Context, cols, rows uint32) error {
	return a.s.Resize(ctx, ptySize(cols), ptySize(rows))
}
