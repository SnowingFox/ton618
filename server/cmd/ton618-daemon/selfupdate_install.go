package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/selfupdate"
)

// errUpdateBusy: another process (the service, or `ton618-daemon update`) is installing.
var errUpdateBusy = errors.New("another update is being installed right now")

// install downloads rel, verifies it and swaps it in. The running binary stays untouched until
// every check passed; the old one is kept as <binary>.bak.
func (u *updater) install(ctx context.Context, rel selfupdate.Release) error {
	lock, ok, err := tryLock(u.lock)
	if err != nil {
		return fmt.Errorf("lock %s: %w", u.lock, err)
	}
	if !ok {
		return errUpdateBusy
	}
	defer lock.release()

	if !u.source.allowed(rel.URL) || !u.source.allowed(rel.ChecksumsURL) || (rel.ChecksumsSigURL != "" && !u.source.allowed(rel.ChecksumsSigURL)) {
		return fmt.Errorf("refusing to download from %s (not this server or a pinned GitHub release)", rel.URL)
	}
	ctx, cancel := context.WithTimeout(ctx, downloadTimeout)
	defer cancel()

	u.logf("self-update: downloading checksums %s", rel.ChecksumsURL)
	sums, err := u.fetchText(ctx, rel.ChecksumsURL, maxChecksumsDownload)
	if err != nil {
		return fmt.Errorf("download checksums: %w", err)
	}
	if err := u.verifyChecksumsSignature(ctx, rel, []byte(sums)); err != nil {
		return err
	}
	want, listed := selfupdate.ParseChecksums(sums)[rel.AssetName]
	if !listed {
		return fmt.Errorf("the checksums file does not list %s", rel.AssetName)
	}
	if extra := strings.ToLower(strings.TrimSpace(rel.SHA256)); extra != "" && extra != want {
		return fmt.Errorf("checksum mismatch: %s is %s in the checksums file but %s in the release", rel.AssetName, want, extra)
	}

	dir := filepath.Dir(u.binary)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(u.binary)+".update-*")
	if err != nil {
		return fmt.Errorf("can't write next to %s: %w", u.binary, err)
	}
	tmpPath := tmp.Name()
	swapped := false
	defer func() {
		if !swapped {
			_ = os.Remove(tmpPath)
		}
	}()
	u.logf("self-update: downloading %s (%s) to %s", rel.AssetName, selfupdate.Display(rel.Version), tmpPath)
	got, n, err := u.download(ctx, rel.URL, tmp)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("download %s: %w", rel.AssetName, err)
	}
	if got != want {
		u.logf("self-update: checksum mismatch for %s: got %s, want %s; not installing", rel.AssetName, got, want)
		return fmt.Errorf("checksum mismatch for %s (got %s, want %s)", rel.AssetName, got, want)
	}
	u.logf("self-update: sha256 of %s matches (%d bytes)", rel.AssetName, n)
	if err := os.Chmod(tmpPath, 0o755); err != nil {
		return err
	}
	out, err := u.runVersion(tmpPath)
	if err != nil {
		return fmt.Errorf("the downloaded binary does not run: %w", err)
	}
	if !selfupdate.Same(lastLine(out), rel.Version) {
		return fmt.Errorf("the downloaded binary says %q, expected %s", lastLine(out), rel.Version)
	}
	u.logf("self-update: the new binary runs (%s)", lastLine(out))

	backup := u.binary + ".bak"
	if err := u.swapInstalledBinary(rel.Version, tmpPath, backup, got); err != nil {
		return err
	}
	swapped = true
	u.logf("self-update: installed %s at %s (previous %s kept as %s)", selfupdate.Display(rel.Version), u.binary, selfupdate.Display(u.current), backup)
	return nil
}

func (u *updater) get(ctx context.Context, rawURL string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "ton618-daemon/"+u.current)
	resp, err := u.http.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return resp, nil
}

func (u *updater) fetchText(ctx context.Context, rawURL string, max int64) (string, error) {
	resp, err := u.get(ctx, rawURL)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		return "", err
	}
	if int64(len(raw)) > max {
		return "", fmt.Errorf("larger than %d bytes", max)
	}
	return string(raw), nil
}

func (u *updater) download(ctx context.Context, rawURL string, dst io.Writer) (sum string, n int64, err error) {
	resp, err := u.get(ctx, rawURL)
	if err != nil {
		return "", 0, err
	}
	defer resp.Body.Close()
	h := sha256.New()
	n, err = io.Copy(io.MultiWriter(dst, h), io.LimitReader(resp.Body, maxDaemonDownload+1))
	if err != nil {
		return "", n, err
	}
	if n > maxDaemonDownload {
		return "", n, fmt.Errorf("larger than %d bytes", maxDaemonDownload)
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// keepBackup makes backup a copy of bin (a hard link when possible), replacing an older one.
func keepBackup(bin, backup string) error {
	tmp := backup + ".tmp"
	_ = os.Remove(tmp)
	if err := os.Link(bin, tmp); err != nil {
		if err := copyFile(bin, tmp); err != nil {
			_ = os.Remove(tmp)
			return err
		}
	}
	return os.Rename(tmp, backup)
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, st.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

func fileMatches(path, sum string) bool {
	got, err := fileSHA256(path)
	return err == nil && got == sum
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
