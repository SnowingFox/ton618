#!/usr/bin/env bash
# Bare-metal iptables hardening for E2B Embed (KVM / Firecracker).
#
# E2B Embed binds 12 ports on the host network (see sandbox/e2b-runtime/embed/docs/REFERENCE.md):
#   - Trusted clients only: 3000 (api), 3002 (client-proxy), optional 3001 (dashboard)
#   - Loopback ONLY (MUST NOT be exposed): 3003, 5007, 5008 (unauthenticated orchestrator gRPC!),
#     5009, 5010, 5016, 5017, 5018, 5109
#
# Usage:
#   TRUSTED_CLIENT_CIDRS="10.20.0.10/32,10.20.0.0/24" \
#   SANDBOX_EGRESS_CIDR="10.11.0.0/16" \
#   ALLOW_DASHBOARD=0 \
#   sudo -E ./sandbox/bare-metal/firewall/apply-iptables.sh
set -euo pipefail

[ "$(id -u)" -eq 0 ] || { echo "error: must run as root" >&2; exit 1; }

# Comma-separated CIDRs permitted to reach E2B API (:3000) and client-proxy (:3002)
# (typically your ton618-server host(s) or reverse proxy). Empty = loopback only.
TRUSTED_CLIENT_CIDRS="${TRUSTED_CLIENT_CIDRS:-}"

# Set to 1 to also allow TRUSTED_CLIENT_CIDRS to reach the E2B dashboard on :3001.
ALLOW_DASHBOARD="${ALLOW_DASHBOARD:-0}"

# Firecracker sandbox namespace subnet(s) whose forwarded egress should be blocked from
# reaching private/RFC1918/metadata networks. Leave empty to skip egress rules if handled upstream.
SANDBOX_EGRESS_CIDRS="${SANDBOX_EGRESS_CIDRS:-}"

# Optional comma-separated ip:port pairs that sandboxes MAY reach inside private ranges
# (for example, a dedicated ton618 server relay address).
SANDBOX_ALLOW_TCP="${SANDBOX_ALLOW_TCP:-}"

# Internal E2B Embed ports that must NEVER be reachable from outside loopback.
INTERNAL_ONLY_PORTS="3003,5007,5008,5009,5010,5016,5017,5018,5109"
CLIENT_PORTS="3000,3002"
if [ "$ALLOW_DASHBOARD" = "1" ]; then
  CLIENT_PORTS="3000,3001,3002"
else
  INTERNAL_ONLY_PORTS="3001,${INTERNAL_ONLY_PORTS}"
fi

BLOCKED_PRIVATE_V4=(
  0.0.0.0/8
  10.0.0.0/8
  100.64.0.0/10
  127.0.0.0/8
  169.254.0.0/16
  172.16.0.0/12
  192.0.0.0/24
  192.0.2.0/24
  192.168.0.0/16
  198.18.0.0/15
  198.51.100.0/24
  203.0.113.0/24
  224.0.0.0/4
  240.0.0.0/4
)

ipt4() { iptables -w 5 "$@"; }
ipt6() { ip6tables -w 5 "$@"; }

ensure_chain4() { ipt4 -N "$1" 2>/dev/null || ipt4 -F "$1"; }
ensure_chain6() { ipt6 -N "$1" 2>/dev/null || ipt6 -F "$1"; }

# 1. Guard all 12 host-network E2B ports (IPv4 + IPv6).
ensure_chain4 E2B-HOST-IN
ipt4 -A E2B-HOST-IN -i lo -j RETURN
ipt4 -A E2B-HOST-IN -p tcp -m multiport --dports "${INTERNAL_ONLY_PORTS}" -j DROP

if [ -n "$TRUSTED_CLIENT_CIDRS" ]; then
  IFS=',' read -r -a cidrs <<< "$TRUSTED_CLIENT_CIDRS"
  for cidr in "${cidrs[@]}"; do
    cidr="$(echo "$cidr" | xargs)"
    [ -n "$cidr" ] || continue
    ipt4 -A E2B-HOST-IN -s "$cidr" -p tcp -m multiport --dports "${CLIENT_PORTS}" -j RETURN
  done
fi
ipt4 -A E2B-HOST-IN -p tcp -m multiport --dports "${CLIENT_PORTS}" -j DROP
ipt4 -A E2B-HOST-IN -j RETURN

while ipt4 -D INPUT -j E2B-HOST-IN 2>/dev/null; do :; done
ipt4 -I INPUT 1 -j E2B-HOST-IN

if command -v ip6tables >/dev/null 2>&1; then
  ensure_chain6 E2B-HOST-IN6
  ipt6 -A E2B-HOST-IN6 -i lo -j RETURN
  ipt6 -A E2B-HOST-IN6 -p tcp -m multiport --dports "3000,3001,3002,3003,5007,5008,5009,5010,5016,5017,5018,5109" -j DROP
  ipt6 -A E2B-HOST-IN6 -j RETURN
  while ipt6 -D INPUT -j E2B-HOST-IN6 2>/dev/null; do :; done
  ipt6 -I INPUT 1 -j E2B-HOST-IN6
fi

# 2. Clamp TCP MSS on forwarded sandbox traffic (avoids stalls on <1500 MTU NICs).
if ! ipt4 -t mangle -C FORWARD -p tcp --tcp-flags SYN,RST SYN -j TCPMSS --clamp-mss-to-pmtu 2>/dev/null; then
  ipt4 -t mangle -I FORWARD 1 -p tcp --tcp-flags SYN,RST SYN -j TCPMSS --clamp-mss-to-pmtu
fi

# 3. Optional sandbox egress isolation (block RFC1918/CGNAT/metadata from Firecracker subnets).
if [ -n "$SANDBOX_EGRESS_CIDRS" ]; then
  ensure_chain4 E2B-VM-EGRESS
  ipt4 -A E2B-VM-EGRESS -m conntrack --ctstate RELATED,ESTABLISHED -j RETURN
  if [ -n "$SANDBOX_ALLOW_TCP" ]; then
    IFS=',' read -r -a allows <<< "$SANDBOX_ALLOW_TCP"
    for entry in "${allows[@]}"; do
      entry="$(echo "$entry" | xargs)"
      [ -n "$entry" ] || continue
      host="${entry%:*}"
      port="${entry##*:}"
      ipt4 -A E2B-VM-EGRESS -d "$host" -p tcp --dport "$port" -j RETURN
    done
  fi
  for blocked in "${BLOCKED_PRIVATE_V4[@]}"; do
    ipt4 -A E2B-VM-EGRESS -d "$blocked" -j DROP
  done
  ipt4 -A E2B-VM-EGRESS -j RETURN

  IFS=',' read -r -a s_cidrs <<< "$SANDBOX_EGRESS_CIDRS"
  for sc in "${s_cidrs[@]}"; do
    sc="$(echo "$sc" | xargs)"
    [ -n "$sc" ] || continue
    while ipt4 -D FORWARD -s "$sc" -j E2B-VM-EGRESS 2>/dev/null; do :; done
    ipt4 -I FORWARD 1 -s "$sc" -j E2B-VM-EGRESS
  done
fi

echo "apply-iptables: applied (client_ports=${CLIENT_PORTS}, trusted='${TRUSTED_CLIENT_CIDRS:-loopback-only}', egress_cidrs='${SANDBOX_EGRESS_CIDRS:-none}')"
