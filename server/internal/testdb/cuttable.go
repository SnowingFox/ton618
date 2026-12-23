package testdb

import (
	"io"
	"net"
	"net/url"
	"sync"
	"testing"
)

// Cuttable is a way to the test database that a test can cut, as if only the database were away.
type Cuttable struct {
	DSN string

	mu    sync.Mutex
	away  bool
	conns map[net.Conn]bool
}

// NewCuttable listens on a free port of this computer and passes everything on to the database of dsn.
func NewCuttable(t testing.TB, dsn string) *Cuttable {
	t.Helper()
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	database := u.Host
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	u.Host = ln.Addr().String()
	c := &Cuttable{DSN: u.String(), conns: map[net.Conn]bool{}}
	t.Cleanup(func() { _ = ln.Close(); c.Cut() })
	go func() {
		for {
			in, err := ln.Accept()
			if err != nil {
				return
			}
			go c.pass(in, database)
		}
	}()
	return c
}

func (c *Cuttable) pass(in net.Conn, database string) {
	out, err := net.Dial("tcp", database)
	if err != nil {
		_ = in.Close()
		return
	}
	c.mu.Lock()
	if c.away {
		c.mu.Unlock()
		_, _ = in.Close(), out.Close()
		return
	}
	c.conns[in], c.conns[out] = true, true
	c.mu.Unlock()
	go func() { _, _ = io.Copy(out, in); _ = out.Close() }()
	_, _ = io.Copy(in, out)
	_ = in.Close()
}

// Cut ends every connection and refuses new ones until Back.
func (c *Cuttable) Cut() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.away = true
	for conn := range c.conns {
		_ = conn.Close()
	}
	clear(c.conns)
}

func (c *Cuttable) Back() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.away = false
}
