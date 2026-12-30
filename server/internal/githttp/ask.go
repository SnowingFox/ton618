// Package githttp asks a Git host over HTTP whether it lets somebody read a repository.
package githttp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"time"

	"github.com/SnowingFox/ton618/server/internal/netguard"
)

// A question ends after timeout, with everything in it. The first request gets firstTry of that, and
// firstConnect to open its connection, so that one that got lost leaves room for a second. That one
// has the rest, at least leastTry.
var (
	timeout      = 10 * time.Second
	firstConnect = 4 * time.Second
	firstTry     = 6 * time.Second
	leastTry     = 2 * time.Second
)

var errNoConnection = fmt.Errorf("the connection didn't open: %w", context.DeadlineExceeded)

// Answer is what a host said. Git is set for a 200 that really came from Git, not from a sign-in page.
// Limited is set when the host was asked too often: that says nothing about access, also as a 403.
type Answer struct {
	Status  int
	Git     bool
	Limited bool
	Until   time.Time // of a limit, when the host says so
}

// Ask asks for the repository whose info/refs address is url, the way git does, with a login or
// without one (secret ""). It reads only as much as tells yes from no: the whole list of a repository
// with many branches and pull requests takes longer than the question may on a slow line (TON-411).
// An error means that the host didn't answer.
func Ask(ctx context.Context, client *http.Client, url, username, secret string) (Answer, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	a, err := askFirst(ctx, client, url, username, secret)
	if end, _ := ctx.Deadline(); err != nil && worthAnother(err) && time.Until(end) >= leastTry {
		return ask(ctx, client, url, username, secret)
	}
	return a, err
}

// askFirst is ask with the limits of the first request.
func askFirst(ctx context.Context, client *http.Client, url, username, secret string) (Answer, error) {
	ctx, cancel := context.WithTimeout(ctx, firstTry)
	defer cancel()
	ctx, giveUp := context.WithCancelCause(ctx)
	defer giveUp(nil)
	opening := time.AfterFunc(firstConnect, func() { giveUp(errNoConnection) })
	defer opening.Stop()
	a, err := ask(httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GotConn: func(httptrace.GotConnInfo) { opening.Stop() },
	}), client, url, username, secret)
	if err != nil && errors.Is(context.Cause(ctx), errNoConnection) {
		return a, errNoConnection
	}
	return a, err
}

// redirectError is a redirect that the client doesn't follow: an answer, and the same one next time.
type redirectError struct{ error }

func (e redirectError) Unwrap() error { return e.error }

func worthAnother(err error) bool {
	var redirect redirectError
	var dns *net.DNSError
	return !errors.As(err, &redirect) && !errors.Is(err, netguard.ErrBlockedAddress) && !(errors.As(err, &dns) && dns.IsNotFound)
}

func ask(ctx context.Context, client *http.Client, url, username, secret string) (Answer, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return Answer{}, err
	}
	req.Header.Set("User-Agent", "git/2.40")
	req.Header.Set("Accept", "application/x-git-upload-pack-advertisement, */*")
	// Version 2 answers with what the server can do instead of the list. A host that doesn't know it
	// ignores the header.
	req.Header.Set("Git-Protocol", "version=2")
	if secret != "" {
		req.SetBasicAuth(username, secret)
	}
	resp, err := client.Do(req)
	if err != nil {
		if resp != nil { // only when CheckRedirect refused
			err = redirectError{err}
		}
		return Answer{}, err
	}
	defer func() {
		cancel() // before Close, so that nothing reads the rest
		_ = resp.Body.Close()
	}()
	a := Answer{Status: resp.StatusCode, Limited: Limited(resp.StatusCode, resp.Header, "")}
	switch a.Status {
	case http.StatusOK:
		a.Git, err = readsAsGit(resp.Header.Get("Content-Type"), resp.Body)
	case http.StatusForbidden:
		text, _ := io.ReadAll(io.LimitReader(resp.Body, 4096)) // the 403 counts, however this ends
		a.Limited = Limited(a.Status, resp.Header, string(text))
	}
	if a.Limited {
		a.Until = LimitedUntil(resp.Header, time.Now())
	}
	return a, err
}

// readsAsGit reads body until it is known whether Git sent it. An error means that it ended before
// that: also a clean end in the middle is a cut answer, not a no. An empty body is a no.
func readsAsGit(contentType string, body io.Reader) (bool, error) {
	var buf []byte
	var err error
	chunk := make([]byte, 1024)
	for {
		if v := start(contentType, buf); v != more {
			return v == yes, nil
		}
		if errors.Is(err, io.EOF) && len(buf) == 0 {
			return false, nil
		}
		if errors.Is(err, io.EOF) {
			return false, io.ErrUnexpectedEOF
		}
		if err != nil {
			return false, err
		}
		var n int
		n, err = body.Read(chunk)
		buf = append(buf, chunk[:n]...)
	}
}
