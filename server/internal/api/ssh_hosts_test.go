package api

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
	"golang.org/x/crypto/ssh"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/grants"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func sshTestKey(t *testing.T) ([]byte, ssh.Signer) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatal(err)
	}
	signer, _ := ssh.NewSignerFromKey(priv)
	return pem.EncodeToMemory(block), signer
}

// startSSHHost runs a minimal SSH server that accepts one key and answers every exec with
// "ok" and exit 0. It returns host, port and its host key.
func startSSHHost(t *testing.T, authorized ssh.PublicKey) (string, int, ssh.PublicKey) {
	t.Helper()
	_, hostSigner := sshTestKey(t)
	cfg := &ssh.ServerConfig{PublicKeyCallback: func(_ ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
		if bytes.Equal(k.Marshal(), authorized.Marshal()) {
			return nil, nil
		}
		return nil, errors.New("denied")
	}}
	cfg.AddHostKey(hostSigner)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				_, chans, reqs, err := ssh.NewServerConn(c, cfg)
				if err != nil {
					return
				}
				go ssh.DiscardRequests(reqs)
				for nc := range chans {
					ch, creqs, err := nc.Accept()
					if err != nil {
						continue
					}
					go func() {
						defer ch.Close()
						for req := range creqs {
							_ = req.Reply(req.Type == "exec", nil)
							if req.Type == "exec" {
								_, _ = ch.Write([]byte("ok\n"))
								status := make([]byte, 4)
								binary.BigEndian.PutUint32(status, 0)
								_, _ = ch.SendRequest("exit-status", false, status)
								return
							}
						}
					}()
				}
			}()
		}
	}()
	host, port, _ := net.SplitHostPort(ln.Addr().String())
	p, _ := strconv.Atoi(port)
	return host, p, hostSigner.PublicKey()
}

// TestSSHHostsAreKeyOnlyDevices is TON-160: an SSH host is added with a key only, after a
// connection test whose host key the person confirms; the key is sealed and never returned;
// the host is a row of "Your devices"; a host migrated from ~/.ssh/config shows "Needs a key"
// until one is added; and nothing can add one as a bare target.
func TestSSHHostsAreKeyOnlyDevices(t *testing.T) {
	store := openAPITestDB(t)
	box, err := grants.NewSecretBox(grants.ParseSecretKey("ton160-api-test"))
	if err != nil {
		t.Fatal(err)
	}
	store.SetSecretSealer(box)
	hub := node.NewNodeHub(db.DefaultWorkspaceID, nil)
	hub.SetSSHHostStore(store)
	srv := NewServer(Dependencies{Config: config.Load(), DB: store, NodeHub: hub})
	h := srv.Router()
	ctx := context.Background()

	key, signer := sshTestKey(t)
	host, port, hostKey := startSSHHost(t, signer.PublicKey())
	name := "devbox-" + uuid.NewString()[:8]
	form := map[string]any{"name": name, "host": host, "port": port, "user": "dev", "privateKey": string(key), "access": "personal"}

	// A bare SSH target is refused.
	if rec := doJSON(t, h, http.MethodPost, "/api/targets", map[string]any{"name": name, "kind": "ssh", "ssh": map[string]any{"host": host, "user": "dev"}}); rec.Code != http.StatusBadRequest {
		t.Fatalf("bare ssh target = %d: %s", rec.Code, rec.Body)
	}
	// Adding without a confirmed host key is refused.
	if rec := doJSON(t, h, http.MethodPost, "/api/devices/ssh", form); rec.Code != http.StatusBadRequest {
		t.Fatalf("add without host key = %d: %s", rec.Code, rec.Body)
	}
	// Bad input never dials.
	bad := map[string]any{"host": "-oProxyCommand=id", "port": 22, "user": "dev", "privateKey": string(key)}
	if rec := doJSON(t, h, http.MethodPost, "/api/devices/ssh/test", bad); rec.Code != http.StatusBadRequest {
		t.Fatalf("hostile host = %d: %s", rec.Code, rec.Body)
	}
	if rec := doJSON(t, h, http.MethodPost, "/api/devices/ssh/test", map[string]any{"host": host, "port": port, "user": "dev", "privateKey": "ssh-ed25519 AAAA pub"}); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Not a private key") {
		t.Fatalf("public key as private = %d: %s", rec.Code, rec.Body)
	}

	// Test: reports the host key.
	rec := doJSON(t, h, http.MethodPost, "/api/devices/ssh/test", form)
	var test sshTestResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &test)
	if rec.Code != http.StatusOK || !test.OK || test.HostKey == "" || !strings.HasPrefix(test.HostKeyFingerprint, "ED25519 SHA256:") {
		t.Fatalf("test = %d %s", rec.Code, rec.Body)
	}
	if test.HostKeyFingerprint != "ED25519 "+ssh.FingerprintSHA256(hostKey) {
		t.Fatalf("host key fingerprint %q", test.HostKeyFingerprint)
	}

	// Confirm a different host key: refused with "Host key changed", nothing stored.
	_, other := sshTestKey(t)
	wrong := map[string]any{}
	for k, v := range form {
		wrong[k] = v
	}
	wrong["hostKey"] = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(other.PublicKey())))
	if rec := doJSON(t, h, http.MethodPost, "/api/devices/ssh", wrong); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "Host key changed") {
		t.Fatalf("wrong host key = %d: %s", rec.Code, rec.Body)
	}

	form["hostKey"] = test.HostKey
	rec = doJSON(t, h, http.MethodPost, "/api/devices/ssh", form)
	if rec.Code != http.StatusCreated {
		t.Fatalf("add = %d %s", rec.Code, rec.Body)
	}
	body := rec.Body.String()
	if strings.Contains(body, "PRIVATE KEY") || strings.Contains(body, "privateKey") {
		t.Fatalf("add response carries the key: %s", body)
	}
	var added struct {
		Device pairedDevice             `json:"device"`
		Target protocol.ExecutionTarget `json:"target"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &added)
	t.Cleanup(func() { _ = store.DeleteSSHHost(context.Background(), added.Target.ID) })
	if added.Device.Kind != "ssh" || added.Device.RunsAs != "ssh" || added.Device.SSH == nil || added.Device.SSH.NeedsKey || added.Device.Access != "personal" {
		t.Fatalf("device = %+v ssh=%+v", added.Device, added.Device.SSH)
	}
	if added.Target.NodeID != db.SSHNodeID(added.Target.ID) || added.Target.SSH == nil || !added.Target.SSH.HasKey {
		t.Fatalf("target = %+v", added.Target)
	}

	// The key is sealed at rest (not plaintext in the row).
	var sealed []byte
	if err := store.Pool().QueryRow(ctx, `SELECT ssh_key_enc FROM execution_targets WHERE id = $1`, added.Target.ID).Scan(&sealed); err != nil || len(sealed) == 0 || bytes.Contains(sealed, []byte("OPENSSH")) {
		t.Fatalf("sealed key: %d bytes err=%v", len(sealed), err)
	}
	var rawCfg string
	_ = store.Pool().QueryRow(ctx, `SELECT ssh_config::text FROM execution_targets WHERE id = $1`, added.Target.ID).Scan(&rawCfg)
	if strings.Contains(rawCfg, "PRIVATE") {
		t.Fatalf("ssh_config holds the key: %s", rawCfg)
	}

	// It is a row of Your devices, and every listing omits the key.
	for _, path := range []string{"/api/devices", "/api/targets", "/api/nodes"} {
		rec := doJSON(t, h, http.MethodGet, path, nil)
		if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "PRIVATE KEY") {
			t.Fatalf("GET %s = %d (leak?)", path, rec.Code)
		}
		if path == "/api/devices" && !strings.Contains(rec.Body.String(), name) {
			t.Fatalf("SSH host not in devices: %s", rec.Body)
		}
	}

	// It runs: the hub serves its node and the target executes over the stored key.
	rt, ok := hub.GetNode(added.Target.NodeID)
	if !ok {
		t.Fatal("hub does not serve the ssh node")
	}
	tgt, _ := store.GetTarget(ctx, added.Target.ID)
	execTarget, err := rt.Target(tgt)
	if err != nil {
		t.Fatalf("build ssh target: %v", err)
	}
	if hs := execTarget.CheckHealth(ctx); !hs.Healthy {
		t.Fatalf("health = %+v", hs)
	}

	// A host from before TON-160 (an ~/.ssh/config alias, no key) migrates to "Needs a key".
	legacy, err := store.CreateTarget(ctx, protocol.ExecutionTarget{
		WorkspaceID: db.DefaultWorkspaceID,
		NodeID:      db.DefaultLocalNodeID,
		Name:        "legacy-" + uuid.NewString()[:8],
		Kind:        protocol.TargetKindSSH,
		SSH:         &protocol.SSHTargetConfig{HostAlias: "cn-devbox", Host: host, Port: port, User: "dev"},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteSSHHost(context.Background(), legacy.ID) })
	if n, err := store.MigrateSSHHostsToDevices(ctx); err != nil || n < 1 {
		t.Fatalf("migrate legacy ssh hosts: n=%d err=%v", n, err)
	}
	migrated, _ := store.GetTarget(ctx, legacy.ID)
	if migrated.NodeID != db.SSHNodeID(legacy.ID) || migrated.SSH.HasKey {
		t.Fatalf("migrated = %+v", migrated)
	}
	if _, err := rt.Target(migrated); err == nil {
		t.Fatal("a host without a key built a target")
	}
	legacyRT, _ := hub.GetNode(migrated.NodeID)
	if _, err := legacyRT.Target(migrated); err == nil {
		t.Fatal("a host without a key connected")
	}
	rec = doJSON(t, h, http.MethodGet, "/api/devices", nil)
	var devices []pairedDevice
	_ = json.Unmarshal(rec.Body.Bytes(), &devices)
	var legacyRow *pairedDevice
	for i := range devices {
		if devices[i].NodeID == migrated.NodeID {
			legacyRow = &devices[i]
		}
	}
	if legacyRow == nil || legacyRow.SSH == nil || !legacyRow.SSH.NeedsKey || legacyRow.Online || legacyRow.Access != "shared" {
		t.Fatalf("legacy row = %+v", legacyRow)
	}

	// Add its key: the first call shows the host key to confirm, the second pins it.
	rec = doJSON(t, h, http.MethodPut, "/api/devices/"+migrated.NodeID+"/ssh-key", map[string]any{"privateKey": string(key)})
	_ = json.Unmarshal(rec.Body.Bytes(), &test)
	if rec.Code != http.StatusUnprocessableEntity || test.HostKey == "" {
		t.Fatalf("key without confirmed host key = %d %s", rec.Code, rec.Body)
	}
	rec = doJSON(t, h, http.MethodPut, "/api/devices/"+migrated.NodeID+"/ssh-key", map[string]any{"privateKey": string(key), "hostKey": test.HostKey})
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "PRIVATE KEY") {
		t.Fatalf("set key = %d %s", rec.Code, rec.Body)
	}
	fixed, _ := store.GetTarget(ctx, legacy.ID)
	if !fixed.SSH.HasKey || fixed.SSH.HostKey == "" {
		t.Fatalf("fixed = %+v", fixed.SSH)
	}

	// Removing the host removes its node and target.
	if rec := doJSON(t, h, http.MethodDelete, "/api/devices/"+added.Device.NodeID, nil); rec.Code != http.StatusOK {
		t.Fatalf("delete = %d %s", rec.Code, rec.Body)
	}
	if _, err := store.GetTarget(ctx, added.Target.ID); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("target still there: %v", err)
	}
}
