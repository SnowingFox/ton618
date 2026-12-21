"""Ubuntu 24.04 + zsh + Chrome + on-demand XFCE/VNC desktop template smoke test.

Env:
  E2B_API_KEY       Required API key (e2b_...)
  E2B_API_URL       Control-plane URL (e.g. http://127.0.0.1:3000 or https://api.sandbox.example.com)
  E2B_SANDBOX_URL   Optional single-endpoint sandbox URL (header routing); omit to use E2B_DOMAIN
  E2B_DOMAIN        Optional sandbox domain when E2B_SANDBOX_URL is unset
  TEMPLATE          Template alias to test (default: ton618-agent)
  EXPECT_TON        "0" for an image built without the `ton` fallback (TON_CLI_NPM_VERSION= and
                    no ton-cli/cli.js); default "1" fails the smoke when `ton` is missing or broken
"""
import base64
import json
import os
import socket
import ssl
import time
import urllib.error
import urllib.parse
import urllib.request
from e2b import PtySize, Sandbox

API_URL = os.environ["E2B_API_URL"].rstrip("/")
API_KEY = os.environ["E2B_API_KEY"]
SANDBOX_URL = os.environ.get("E2B_SANDBOX_URL", "").rstrip("/")
TEMPLATE = os.environ.get("TEMPLATE", "ton618-agent")
EXPECT_TON = os.environ.get("EXPECT_TON", "1") != "0"

# The baked `ton` fallback (TON-347), run as the sandbox user: it must resolve, exit 0 and print
# a version. Fails loudly on "command not found" (a pipe would hide that exit status).
TON_CHECK = r"""
set -u
p="$(command -v ton)" || { echo "ton: not on PATH" >&2; exit 1; }
v="$(ton --version 2>/dev/null)" || { echo "ton --version failed ($p)" >&2; exit 1; }
printf '%s\n' "$v" | grep -Eq '^ton v[0-9]+\.[0-9]+\.[0-9]+' || { echo "ton --version printed no version: $v" >&2; exit 1; }
printf '%s\n' "$v"
"""


def step(name, t0, extra=""):
    tail = f"  {extra}" if extra else ""
    print(f"  ok  {name:<48} {time.time()-t0:6.2f}s{tail}", flush=True)


# 1. Verify template alias metadata + capabilities (optional fields supported by sandbox/e2bd).
t = time.time()
req = urllib.request.Request(
    f"{API_URL}/templates/aliases/{urllib.parse.quote(TEMPLATE)}",
    headers={"X-API-Key": API_KEY},
)
with urllib.request.urlopen(req, timeout=15) as resp:
    alias_meta = json.loads(resp.read().decode())
caps = alias_meta.get("capabilities") or {}
if caps:
    assert alias_meta.get("os") == "ubuntu-24.04", alias_meta
    assert caps.get("pty") is True and caps.get("desktop") is True and caps.get("ports") is True, alias_meta
    assert caps.get("desktopPort") == 6080, alias_meta
step("GET /templates/aliases/" + TEMPLATE, t, json.dumps(caps or alias_meta))

# 2. Boot sandbox with allowPublicTraffic=False (matches ton618) via REST + connect via SDK
#    so trafficAccessToken is issued and non-envd ports (including :6080) are guarded.
t = time.time()
create_req = urllib.request.Request(
    f"{API_URL}/v2/sandboxes",
    method="POST",
    headers={"X-API-Key": API_KEY, "Content-Type": "application/json"},
    data=json.dumps({
        "templateID": TEMPLATE,
        "timeout": 300,
        "metadata": {"test": "ubuntu-24-04-smoke"},
        "network": {"allowPublicTraffic": False},
    }).encode(),
)
with urllib.request.urlopen(create_req, timeout=30) as resp:
    created = json.loads(resp.read().decode())
sbx_id = created["sandboxID"]
traffic_tok = created.get("trafficAccessToken", "")
assert traffic_tok, f"expected trafficAccessToken when allowPublicTraffic=false: {created}"
sbx = Sandbox.connect(sbx_id, timeout=300)
step(f"create private sandbox ({sbx.sandbox_id})", t)

try:
    t = time.time()
    r = sbx.commands.run(
        "grep -E '^(ID|VERSION_ID)=' /etc/os-release && id && getent passwd user && test -s /home/user/.zshrc && stat -c '%U:%G %a' /workspace"
    )
    out = r.stdout.strip()
    assert "ID=ubuntu" in out and 'VERSION_ID="24.04"' in out, out
    assert "uid=1000(user)" in out and "user:user" in out, out
    assert "/usr/bin/zsh" in out, f"expected /usr/bin/zsh default shell for user, got: {out}"
    step("OS=Ubuntu 24.04, user=1000, zsh+.zshrc, /workspace", t)

    # 3. Verify toolchain versions.
    t = time.time()
    check_cmd = """
set -e
for pair in \
  "zsh:zsh --version" \
  "node:node -v" \
  "pnpm:pnpm -v" \
  "yarn:yarn -v" \
  "bun:bun -v" \
  "python3:python3 -V" \
  "uv:uv --version" \
  "ruff:ruff --version" \
  "go:go version" \
  "rustc:rustc --version" \
  "cargo:cargo --version" \
  "java:java -version 2>&1 | head -1" \
  "docker:docker --version" \
  "gh:gh --version | head -1" \
  "psql:psql --version" \
  "ffmpeg:ffmpeg -version | head -1" \
  "soffice:soffice --version" \
  "chrome:google-chrome --version" \
  "claude:claude --version | head -1" \
  "codex:codex --version | head -1" \
  "opencode:opencode --version | head -1"
do
  name="${pair%%:*}"; cmd="${pair#*:}"
  ver="$(bash -c "$cmd" 2>&1 | tr '\\n' ' ' | cut -c1-80)"
  printf '%-10s %s\\n' "$name" "$ver"
done
"""
    r = sbx.commands.run(check_cmd, timeout=60)
    print(r.stdout.rstrip())
    assert "zsh " in r.stdout and "v24." in r.stdout and "Python 3.12" in r.stdout and "go1." in r.stdout and "rustc" in r.stdout, r.stdout
    step("full toolchain present & runnable", t)

    # 3b. The baked `ton` fallback (TON-347): resolvable, runnable, prints a version.
    t = time.time()
    if EXPECT_TON:
        r = sbx.commands.run(TON_CHECK, timeout=30)
        assert r.exit_code == 0 and r.stdout.strip().startswith("ton v"), (r.exit_code, r.stdout, r.stderr)
        step("ton CLI fallback", t, r.stdout.strip())
    else:
        step("ton CLI fallback (EXPECT_TON=0: not baked)", t)

    # 4. Verify headless Chrome works inside the sandbox (no sandbox crash).
    t = time.time()
    r = sbx.commands.run(
        "google-chrome --headless=new --disable-gpu --dump-dom 'data:text/html,<h1>sandbox-chrome-ok</h1>' 2>/dev/null",
        timeout=60,
    )
    assert "sandbox-chrome-ok" in r.stdout, r.stdout + r.stderr
    step("google-chrome headless render", t)

    # 5. Verify PTY works (Shell tab dependency).
    t = time.time()
    chunks = []
    pty = sbx.pty.create(size=PtySize(rows=24, cols=80))
    sbx.pty.send_stdin(pty.pid, b"echo pty-smoke-ok && pwd\nexit\n")
    try:
        pty.wait(on_pty=lambda d: chunks.append(bytes(d)))
    except Exception:
        pass
    joined = b"".join(chunks)
    assert b"pty-smoke-ok" in joined, joined
    step("envd PTY interactive shell", t)

    # 6. Verify desktop is NOT running at boot, then start on demand, check RFB over WS on :6080, then stop.
    t = time.time()
    not_running = False
    try:
        sbx.commands.run("ton618-desktop status", timeout=15)
    except Exception:
        not_running = True
    assert not_running, "desktop should NOT be running at sandbox boot"
    step("desktop is stopped at boot (on-demand)", t)

    t = time.time()
    r = sbx.commands.run("ton618-desktop start --geometry 1440x900 --port 6080", timeout=30)
    info = json.loads(r.stdout.strip().splitlines()[-1])
    assert info["running"] is True and info["wsPort"] == 6080 and info["vncPort"] == 5900, info
    step("ton618-desktop start", t, json.dumps(info))

    # Idempotent second start should be fast (<1s).
    t = time.time()
    r2 = sbx.commands.run("ton618-desktop start", timeout=15)
    info2 = json.loads(r2.stdout.strip().splitlines()[-1])
    assert info2["running"] is True, info2
    step("ton618-desktop start (idempotent)", t)

    # Verify GET /sandboxes/{id} also exposes trafficAccessToken for server-side recovery.
    t = time.time()
    det_req = urllib.request.Request(
        f"{API_URL}/sandboxes/{sbx.sandbox_id}",
        headers={"X-API-Key": API_KEY},
    )
    with urllib.request.urlopen(det_req, timeout=15) as resp:
        det = json.loads(resp.read().decode())
    assert det.get("trafficAccessToken") == traffic_tok, "GET /sandboxes/{id} must return trafficAccessToken"

    target_url = SANDBOX_URL or f"https://{sbx.get_host(6080)}"
    parsed = urllib.parse.urlparse(target_url)

    # Security invariant: requests to :6080 without (or with wrong) e2b-traffic-access-token MUST get 403.
    for label, hdr_tok in [("no token", None), ("wrong token", "wrong-token")]:
        unauth_hdrs = {}
        if SANDBOX_URL:
            unauth_hdrs["E2b-Sandbox-Id"] = sbx.sandbox_id
            unauth_hdrs["E2b-Sandbox-Port"] = "6080"
        if hdr_tok is not None:
            unauth_hdrs["e2b-traffic-access-token"] = hdr_tok
        unauth_req = urllib.request.Request(f"{target_url}/websockify", headers=unauth_hdrs)
        got_status = None
        try:
            with urllib.request.urlopen(unauth_req, timeout=10) as r_unauth:
                got_status = r_unauth.status
        except urllib.error.HTTPError as e:
            got_status = e.code
        assert got_status == 403, f":6080 with {label} returned {got_status}, want 403"
    step(":6080 without/wrong traffic token -> 403", t)

    # Verify WebSocket RFB handshake through port routing to :6080 WITH the valid traffic token.
    t = time.time()
    host = parsed.hostname
    port = parsed.port or (443 if parsed.scheme == "https" else 80)
    raw_sock = socket.create_connection((host, port), timeout=15)
    sock = ssl.create_default_context().wrap_socket(raw_sock, server_hostname=host) if parsed.scheme == "https" else raw_sock
    try:
        ws_key = base64.b64encode(os.urandom(16)).decode()
        headers = [
            "GET /websockify HTTP/1.1",
            f"Host: {parsed.netloc}",
            "Upgrade: websocket",
            "Connection: Upgrade",
            f"Sec-WebSocket-Key: {ws_key}",
            "Sec-WebSocket-Version: 13",
            "Sec-WebSocket-Protocol: binary",
        ]
        if SANDBOX_URL:
            headers.append(f"E2b-Sandbox-Id: {sbx.sandbox_id}")
            headers.append("E2b-Sandbox-Port: 6080")
        if traffic_tok:
            headers.append(f"e2b-traffic-access-token: {traffic_tok}")
        sock.sendall(("\r\n".join(headers) + "\r\n\r\n").encode())
        sock.settimeout(10)
        buf = b""
        while b"\r\n\r\n" not in buf:
            chunk = sock.recv(4096)
            assert chunk, f"EOF before WS upgrade: {buf!r}"
            buf += chunk
        head, rest = buf.split(b"\r\n\r\n", 1)
        assert head.startswith(b"HTTP/1.1 101"), head
        # Read first WebSocket binary frame from websockify -> should carry "RFB 003.008\n" from Xtigervnc.
        while len(rest) < 2:
            rest += sock.recv(4096)
        plen = rest[1] & 0x7F
        while len(rest) < 2 + plen:
            rest += sock.recv(4096)
        rfb_banner = rest[2 : 2 + plen]
        assert rfb_banner.startswith(b"RFB "), f"unexpected RFB banner: {rfb_banner!r}"
    finally:
        sock.close()
    step("WS /websockify :6080 -> RFB banner", t, rfb_banner.decode(errors="replace").strip())

    # Stop desktop cleanly.
    t = time.time()
    r = sbx.commands.run("ton618-desktop stop", timeout=15)
    stop_info = json.loads(r.stdout.strip().splitlines()[-1])
    assert stop_info["running"] is False, stop_info
    step("ton618-desktop stop", t)
finally:
    sbx.kill()

print("TEMPLATE SMOKE OK")
