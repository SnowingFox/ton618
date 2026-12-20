#!/usr/bin/env bash
# Bare-metal Linux pre-flight check for E2B Embed (KVM / Firecracker).
# Run directly on the target Ubuntu 24.04 / Debian 12+ host before deploying.
#
# Usage:
#   ./sandbox/bare-metal/preflight.sh [--min-free-gib 40] [--min-ram-gib 12] [--data-dir /var/lib/e2b]
set -euo pipefail

MIN_FREE_GIB="${PF_MIN_FREE_GIB:-40}"
MIN_RAM_GIB="${PF_MIN_RAM_GIB:-12}"
DATA_DIR="${PF_DATA_DIR:-/var/lib/e2b}"

usage() {
  cat <<'EOF'
Usage: preflight.sh [options]

Checks whether a bare-metal Linux host is ready for E2B Embed (KVM / Firecracker):
  - Architecture (x86_64 / aarch64) and 4 KiB kernel page size
  - /dev/kvm, /dev/net/tun, and CPU hardware virtualization (vmx / svm / arm64 EL2)
  - Kernel version (>= 6.8 x86_64, >= 6.10 aarch64) and glibc (>= 2.34)
  - cgroup v2 unified hierarchy
  - Filesystem type (xfs / ext4 / btrfs) and available disk space
  - Host RAM and 2 MiB hugepages capacity estimate
  - Network interfaces, MTU, IP forwarding, nbd module, and host tools (Docker >= 27, Compose >= 2.24)

Options:
  --min-free-gib <N>   Minimum free GiB required on root/data filesystem (default: 40)
  --min-ram-gib <N>    Minimum host RAM in GiB (default: 12)
  --data-dir <path>    Storage path to inspect (default: /var/lib/e2b)
  -h, --help           Show this help
EOF
}

while [ $# -gt 0 ]; do
  case "$1" in
    --min-free-gib)
      shift
      [ $# -gt 0 ] || { echo "error: --min-free-gib requires a number" >&2; exit 2; }
      MIN_FREE_GIB="$1"
      ;;
    --min-ram-gib)
      shift
      [ $# -gt 0 ] || { echo "error: --min-ram-gib requires a number" >&2; exit 2; }
      MIN_RAM_GIB="$1"
      ;;
    --data-dir)
      shift
      [ $# -gt 0 ] || { echo "error: --data-dir requires a path" >&2; exit 2; }
      DATA_DIR="$1"
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "error: unknown option: $1" >&2
      usage >&2
      exit 2
      ;;
  esac
  shift
done

PASS_COUNT=0
WARN_COUNT=0
FAIL_COUNT=0

pass() { PASS_COUNT=$((PASS_COUNT + 1)); printf '[PASS] %s\n' "$1"; }
warn() { WARN_COUNT=$((WARN_COUNT + 1)); printf '[WARN] %s\n' "$1"; [ -n "${2:-}" ] && printf '       NOTE: %s\n' "$2"; }
fail() { FAIL_COUNT=$((FAIL_COUNT + 1)); printf '[FAIL] %s\n' "$1" >&2; [ -n "${2:-}" ] && printf '       FIX:  %s\n' "$2" >&2; }

version_ge() {
  [ "$(printf '%s\n%s\n' "$2" "$1" | sort -V | head -n1)" = "$2" ]
}

echo "=== ton618 E2B Bare-Metal Pre-Flight Check ==="
echo "Host: $(hostname 2>/dev/null || echo unknown) | Date: $(date -u +%Y-%m-%dT%H:%M:%SZ)"
echo ""

# 1. OS & Architecture
OS_NAME="$(uname -s)"
if [ "$OS_NAME" != "Linux" ]; then
  fail "OS is ${OS_NAME}; E2B Embed requires bare-metal Linux" \
       "Run this script on an Ubuntu 24.04 or Debian 12+ Linux host with KVM."
  exit 1
fi

if [ -r /etc/os-release ]; then
  # shellcheck disable=SC1091
  . /etc/os-release
  pass "Linux distro: ${PRETTY_NAME:-unknown}"
fi

ARCH="$(uname -m)"
case "$ARCH" in
  x86_64|aarch64)
    pass "Architecture: ${ARCH}"
    ;;
  *)
    fail "Unsupported architecture: ${ARCH}" \
         "E2B Embed supports x86_64 and aarch64 hosts only."
    ;;
esac

# 2. Kernel page size (4 KiB required for 2 MiB hugepages & memory snapshots)
PAGE_SIZE="$(getconf PAGESIZE 2>/dev/null || echo 0)"
if [ "$PAGE_SIZE" = "4096" ]; then
  pass "Kernel page size: 4096 bytes (4 KiB)"
else
  fail "Kernel page size is ${PAGE_SIZE} bytes (need 4096)" \
       "Boot a 4 KiB-page kernel (Ubuntu 24.04 default on x86_64 and aarch64)."
fi

# 3. Kernel version & glibc
KERNEL_RAW="$(uname -r)"
KERNEL_VER="${KERNEL_RAW%%-*}"
KERNEL_FLOOR="6.8"
[ "$ARCH" = "aarch64" ] && KERNEL_FLOOR="6.10"
if version_ge "$KERNEL_VER" "$KERNEL_FLOOR"; then
  pass "Kernel version: ${KERNEL_RAW} (>= ${KERNEL_FLOOR})"
else
  fail "Kernel ${KERNEL_RAW} is older than ${KERNEL_FLOOR}" \
       "Install a newer kernel (e.g. apt-get install linux-generic-hwe-24.04) and reboot. For non-KVM / older kernels, use sandbox/e2bd/."
fi

GLIBC_VER="$(ldd --version 2>/dev/null | awk 'NR==1{print $NF}' || echo 0)"
if version_ge "${GLIBC_VER:-0}" "2.34"; then
  pass "glibc version: ${GLIBC_VER} (>= 2.34)"
else
  fail "glibc ${GLIBC_VER} is older than 2.34" \
       "Use Ubuntu 24.04 LTS or Debian 12+."
fi

# 4. CPU virtualization & /dev/kvm
CPU_CORES="$(nproc 2>/dev/null || echo 0)"
if [ "$ARCH" = "x86_64" ]; then
  VIRT_FLAGS="$(grep -m1 -oE '\b(vmx|svm)\b' /proc/cpuinfo 2>/dev/null || true)"
  if [ -n "$VIRT_FLAGS" ]; then
    pass "CPU virtualization extension: ${VIRT_FLAGS} (${CPU_CORES} logical CPUs)"
  else
    fail "No VT-x (vmx) or AMD-V (svm) flag in /proc/cpuinfo (${CPU_CORES} logical CPUs)" \
         "Enable Intel VT-x / AMD-V in BIOS/UEFI firmware, or use sandbox/e2bd/ Docker fallback."
  fi
else
  pass "arm64 host (${CPU_CORES} logical CPUs; verify EL2 boot if /dev/kvm is absent)"
fi

if [ -c /dev/kvm ]; then
  if [ -r /dev/kvm ] && [ -w /dev/kvm ]; then
    pass "/dev/kvm present and readable/writable"
  else
    warn "/dev/kvm exists but current user lacks rw access (root / kvm group required)" \
         "Add your operator user to the kvm group or run Docker Compose with privileged host-setup."
  fi
else
  fail "/dev/kvm is missing" \
       "Load kvm_intel / kvm_amd (x86_64) or ensure EL2 / nested virt (arm64). Without KVM, deploy sandbox/e2bd/ instead."
fi

if [ -c /dev/net/tun ]; then
  pass "/dev/net/tun present"
else
  fail "/dev/net/tun is missing" "Run: sudo modprobe tun"
fi

# 5. cgroup v2
if [ -f /sys/fs/cgroup/cgroup.controllers ]; then
  CONTROLLERS="$(cat /sys/fs/cgroup/cgroup.controllers 2>/dev/null || true)"
  pass "cgroup v2 unified hierarchy mounted (${CONTROLLERS})"
else
  fail "cgroup v2 is not mounted at /sys/fs/cgroup" \
       "Boot with systemd.unified_cgroup_hierarchy=1 (default on Ubuntu 24.04 / Debian 12+)."
fi

# 6. Memory & HugePages
MEM_TOTAL_KIB="$(awk '/^MemTotal:/{print $2}' /proc/meminfo 2>/dev/null || echo 0)"
MEM_AVAIL_KIB="$(awk '/^MemAvailable:/{print $2}' /proc/meminfo 2>/dev/null || echo 0)"
MEM_TOTAL_GIB="$((MEM_TOTAL_KIB / 1024 / 1024))"
MEM_AVAIL_GIB="$((MEM_AVAIL_KIB / 1024 / 1024))"
HP_SIZE_KIB="$(awk '/^Hugepagesize:/{print $2}' /proc/meminfo 2>/dev/null || echo 0)"
HP_TOTAL="$(awk '/^HugePages_Total:/{print $2}' /proc/meminfo 2>/dev/null || echo 0)"
HP_FREE="$(awk '/^HugePages_Free:/{print $2}' /proc/meminfo 2>/dev/null || echo 0)"

if [ "$MEM_TOTAL_GIB" -ge "$MIN_RAM_GIB" ]; then
  pass "Memory: ${MEM_TOTAL_GIB} GiB total, ${MEM_AVAIL_GIB} GiB available (>= ${MIN_RAM_GIB} GiB)"
else
  fail "Memory: ${MEM_TOTAL_GIB} GiB total (minimum ${MIN_RAM_GIB} GiB recommended)" \
       "Provision >= 12 GiB RAM (64+ GiB recommended for concurrent 8 GiB ton618 Large sandboxes)."
fi

if [ "$HP_SIZE_KIB" = "2048" ]; then
  HP_GIB="$((HP_TOTAL * 2 / 1024))"
  LARGE_SLOTS="$((HP_GIB / 8))"
  pass "HugePages: ${HP_SIZE_KIB} KiB page size, ${HP_TOTAL} reserved (${HP_GIB} GiB, ${HP_FREE} free; ~${LARGE_SLOTS} x 8 GiB Large slots)"
  if [ "$HP_TOTAL" -lt 4096 ]; then
    warn "HugePages pool (${HP_GIB} GiB) holds fewer than one 8 GiB ton618 Large sandbox" \
         "Set HUGEPAGES in sandbox/bare-metal/.env (e.g. 16384 = 32 GiB, 32768 = 64 GiB) before running docker compose up."
  fi
else
  warn "Default Hugepagesize is ${HP_SIZE_KIB} KiB (E2B Embed expects 2048 KiB / 2 MiB pages)"
fi

# 7. Disk & Filesystem (root + data dir)
INSPECT_PATH="$DATA_DIR"
while [ ! -e "$INSPECT_PATH" ] && [ "$INSPECT_PATH" != "/" ]; do
  INSPECT_PATH="$(dirname "$INSPECT_PATH")"
done

FS_TYPE="$(df -T "$INSPECT_PATH" 2>/dev/null | awk 'NR==2{print $2}' || echo unknown)"
FREE_GIB="$(df -BG --output=avail "$INSPECT_PATH" 2>/dev/null | tail -n1 | tr -dc '0-9' || echo 0)"
case "$FS_TYPE" in
  xfs|ext4|btrfs)
    pass "Filesystem for ${DATA_DIR} (${INSPECT_PATH}): ${FS_TYPE}"
    ;;
  *)
    warn "Filesystem for ${DATA_DIR} (${INSPECT_PATH}) is '${FS_TYPE}' (prefer xfs, ext4, or btrfs)" \
         "Mount an NVMe/SSD volume formatted with ext4, xfs, or btrfs at ${DATA_DIR}."
    ;;
esac

if [ "${FREE_GIB:-0}" -ge "$MIN_FREE_GIB" ]; then
  pass "Free disk on ${INSPECT_PATH}: ${FREE_GIB} GiB (>= ${MIN_FREE_GIB} GiB)"
else
  fail "Only ${FREE_GIB} GiB free on ${INSPECT_PATH} (need >= ${MIN_FREE_GIB} GiB)" \
       "Free space or mount a larger NVMe/SSD volume (200+ GiB recommended for templates & snapshots)."
fi

# 8. Network interfaces, MTU, IP forwarding
DEFAULT_IF="$(ip -4 route show default 2>/dev/null | awk '{for(i=1;i<=NF;i++) if($i=="dev"){print $(i+1); exit}}' || true)"
if [ -n "$DEFAULT_IF" ]; then
  IF_MTU="$(cat "/sys/class/net/${DEFAULT_IF}/mtu" 2>/dev/null || echo 0)"
  IF_STATE="$(cat "/sys/class/net/${DEFAULT_IF}/operstate" 2>/dev/null || echo unknown)"
  IF_IP="$(ip -4 -o addr show dev "$DEFAULT_IF" 2>/dev/null | awk '{print $4; exit}' || echo none)"
  pass "Default NIC: ${DEFAULT_IF} (state=${IF_STATE}, ip=${IF_IP}, mtu=${IF_MTU})"
  if [ "$IF_MTU" -gt 0 ] && [ "$IF_MTU" -lt 1500 ]; then
    warn "Default NIC ${DEFAULT_IF} MTU is ${IF_MTU} (< 1500)" \
         "Ensure TCP MSS clamping is active (E2B host-setup + firewall/apply-iptables.sh install it automatically)."
  fi
else
  warn "No default IPv4 route detected" "Verify host routing if sandboxes require outbound internet access."
fi

IP_FWD="$(cat /proc/sys/net/ipv4/ip_forward 2>/dev/null || echo 0)"
if [ "$IP_FWD" = "1" ]; then
  pass "net.ipv4.ip_forward = 1"
else
  warn "net.ipv4.ip_forward = ${IP_FWD} (sandbox egress needs IPv4 forwarding)" \
       "Apply sandbox/bare-metal/sysctl/90-ton618-e2b.conf (sets net.ipv4.ip_forward=1)."
fi

# 9. nbd kernel module & host tools
if modprobe -n nbd >/dev/null 2>&1; then
  pass "Kernel module 'nbd' is available"
else
  fail "Kernel module 'nbd' is missing" \
       "Install linux-modules-$(uname -r) (or linux-modules-extra-$(uname -r)) and reboot."
fi

MISSING_TOOLS=()
for tool in iptables rsync mkfs.ext4 tune2fs e2fsck ip; do
  command -v "$tool" >/dev/null 2>&1 || MISSING_TOOLS+=("$tool")
done
if [ "${#MISSING_TOOLS[@]}" -eq 0 ]; then
  pass "Required host utilities installed (iptables, rsync, e2fsprogs, iproute2)"
else
  fail "Missing host utilities: ${MISSING_TOOLS[*]}" \
       "Run: sudo apt-get update && sudo apt-get install -y iptables rsync e2fsprogs iproute2"
fi

# 10. Docker Engine & Compose v2
if command -v docker >/dev/null 2>&1; then
  DOCKER_VER="$(docker version --format '{{.Server.Version}}' 2>/dev/null || docker --version | awk '{print $3}' | tr -d ',')"
  DOCKER_MAJOR="${DOCKER_VER%%.*}"
  if [[ "$DOCKER_MAJOR" =~ ^[0-9]+$ ]] && [ "$DOCKER_MAJOR" -ge 27 ]; then
    pass "Docker Engine: ${DOCKER_VER} (>= 27)"
  else
    fail "Docker Engine ${DOCKER_VER} is older than 27 (or daemon unreachable)" \
         "Install Docker Engine 27+ (https://docs.docker.com/engine/install/ubuntu/) and ensure dockerd is running."
  fi

  COMPOSE_VER="$(docker compose version --short 2>/dev/null | sed 's/^v//' || echo 0)"
  if version_ge "$COMPOSE_VER" "2.24.0"; then
    pass "Docker Compose: ${COMPOSE_VER} (>= 2.24.0)"
  else
    fail "Docker Compose ${COMPOSE_VER} is older than 2.24.0" \
         "Install docker-compose-plugin >= 2.24 (required for include/required env_file syntax)."
  fi
else
  fail "Docker CLI not found" \
       "Install Docker Engine 27+ with Compose plugin v2.24+."
fi

echo ""
echo "=== Summary: ${PASS_COUNT} passed, ${WARN_COUNT} warnings, ${FAIL_COUNT} failed ==="
if [ "$FAIL_COUNT" -gt 0 ]; then
  echo "Host is NOT ready for bare-metal KVM E2B Embed. Fix the items above, or use sandbox/e2bd/ for non-KVM Docker hosts." >&2
  exit 1
fi
echo "Host is READY for E2B Embed bare-metal KVM deployment."
