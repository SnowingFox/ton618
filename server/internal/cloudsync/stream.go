package cloudsync

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"time"

	"github.com/google/uuid"
)

// A save goes to the server while it is made. The sandbox needs no room for it: its disk can be nearly full, and /tmp is
// memory at some providers.

// streamPatience is how long one read waits for bytes. Git can work for minutes before it has the first one.
var streamPatience = 20 * time.Second

type stream struct {
	stop   context.CancelFunc
	frames chan []byte // closed at the end; err and sum are set then
	err    error
	size   int64
	sum    string

	at   int64  // where last begins
	last []byte // again for a server that didn't get the answer
}

func (ep *Endpoint) startStream(ctx context.Context, dir string, q Request) (Response, error) {
	write, err := ep.SaveWork(ctx, dir, q.Limits)
	if err != nil {
		return Response{}, err
	}
	sctx, stop := context.WithCancel(context.WithoutCancel(ctx)) // it lives until close, not only for this request
	s := &stream{stop: stop, frames: make(chan []byte, 4)}
	go s.run(sctx, write)
	id := uuid.NewString()
	t := &transfer{request: q, stream: s}
	t.timer = time.AfterFunc(15*time.Minute, func() { ep.close(id) })
	ep.transfers.Store(id, t)
	return Response{ID: id, Kind: q.Kind}, nil
}

func (s *stream) run(ctx context.Context, write func(context.Context, io.Writer) error) {
	defer close(s.frames)
	h := sha256.New()
	w := &frameWriter{ctx: ctx, out: s.frames}
	err := write(ctx, io.MultiWriter(h, w))
	if err == nil {
		err = w.flush()
	}
	s.err, s.size, s.sum = err, w.size, hex.EncodeToString(h.Sum(nil))
}

// read returns the bytes at offset: the next ones, or the last ones again. No bytes and no checksum: there are none yet. The
// checksum comes with the size, after the last byte.
func (s *stream) read(ctx context.Context, offset int64) (Response, error) {
	next := s.at + int64(len(s.last))
	if offset == s.at && len(s.last) > 0 {
		return Response{Data: s.last}, nil
	}
	if offset != next {
		return Response{}, errors.New("the save is not read in order")
	}
	wait := time.NewTimer(streamPatience)
	defer wait.Stop()
	select {
	case b, more := <-s.frames:
		if more {
			s.at, s.last = next, b
			return Response{Data: b}, nil
		}
		if s.err != nil {
			return Response{}, s.err
		}
		return Response{Size: s.size, ArchiveSHA256: s.sum}, nil
	case <-wait.C:
		return Response{}, nil
	case <-ctx.Done():
		return Response{}, ctx.Err()
	}
}

// frameWriter cuts what is written into frames.
type frameWriter struct {
	ctx  context.Context
	out  chan<- []byte
	part []byte
	size int64
}

func (w *frameWriter) Write(b []byte) (int, error) {
	n := len(b)
	for len(b) > 0 {
		k := min(len(b), FrameSize-len(w.part))
		w.part = append(w.part, b[:k]...)
		if b = b[k:]; len(w.part) == FrameSize {
			if err := w.flush(); err != nil {
				return 0, err
			}
		}
	}
	return n, nil
}

func (w *frameWriter) flush() error {
	if len(w.part) == 0 {
		return nil
	}
	select {
	case w.out <- w.part:
		w.size += int64(len(w.part))
		w.part = nil
		return nil
	case <-w.ctx.Done():
		return w.ctx.Err()
	}
}
