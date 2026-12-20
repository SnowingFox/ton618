package main

import (
	"context"
	"fmt"
	"log"
	"net"
	"os/exec"
	"strings"
)

// Firewall keeps the DOCKER-USER and INPUT iptables rules that stop sandboxes
// from reaching anything but the public internet (plus explicitly allowed destinations).
type Firewall struct {
	cfg        *Config
	dns        []string
	allow      []string // "ip:port" tcp destinations sandboxes may reach despite private ranges
	hosts      []string // extra /etc/hosts lines "name:ip"
	relayPorts []string // tcp ports on the bridge gateway that sandboxes may reach (relays)
	apiFrom    []string // sources allowed to reach the API port (besides loopback)
}

func NewFirewall(cfg *Config) *Firewall {
	f := &Firewall{cfg: cfg}
	f.dns = splitList(env("E2BD_SANDBOX_DNS", "1.1.1.1,8.8.8.8"))
	f.allow = splitList(env("E2BD_ALLOW_TCP", ""))
	f.hosts = splitList(env("E2BD_EXTRA_HOSTS", ""))
	f.apiFrom = splitList(env("E2BD_API_ALLOW_FROM", ""))
	return f
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func (f *Firewall) DNS() []string        { return f.dns }
func (f *Firewall) ExtraHosts() []string { return f.hosts }

var blockedV4 = []string{
	"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16",
	"172.16.0.0/12", "192.0.0.0/24", "192.0.2.0/24", "192.168.0.0/16", "198.18.0.0/15",
	"198.51.100.0/24", "203.0.113.0/24", "224.0.0.0/4", "240.0.0.0/4",
}

func ipt(args ...string) error {
	out, err := exec.Command("iptables", append([]string{"-w", "5"}, args...)...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("iptables %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

// Apply (re)builds the E2B-SANDBOX chain and hooks it into DOCKER-USER and INPUT.
//
// Sandbox -> anything:
//   - established/related: accept (replies to the proxy's connections)
//   - DNS to the configured public resolvers: accept
//   - explicit allow list (ip:port): accept
//   - private, loopback, link-local (metadata), multicast, reserved: drop
//   - everything else (public internet): accept, unless on the offline network
//
// Sandbox -> host (INPUT): drop everything except established replies and explicit
// bridge relay ports, so sandboxes cannot reach host ports (sshd, docker-proxy, host daemons).
func (f *Firewall) Apply(ctx context.Context) error {
	subnets := []string{f.cfg.Subnet, f.cfg.SubnetInternal}
	bridges := []string{f.cfg.Bridge, f.cfg.BridgeInternal}
	for _, ch := range []string{"E2B-SANDBOX", "E2B-SANDBOX-IN"} {
		if ipt("-N", ch) != nil {
			if err := ipt("-F", ch); err != nil {
				return err
			}
		}
	}
	// Forward chain
	rules := [][]string{
		{"-A", "E2B-SANDBOX", "-m", "conntrack", "--ctstate", "RELATED,ESTABLISHED", "-j", "RETURN"},
		{"-A", "E2B-SANDBOX", "-i", f.cfg.BridgeInternal, "-j", "DROP"},
	}
	for _, d := range f.dns {
		if net.ParseIP(d) == nil {
			continue
		}
		rules = append(rules,
			[]string{"-A", "E2B-SANDBOX", "-d", d, "-p", "udp", "--dport", "53", "-j", "RETURN"},
			[]string{"-A", "E2B-SANDBOX", "-d", d, "-p", "tcp", "--dport", "53", "-j", "RETURN"})
	}
	for _, a := range f.allow {
		host, port, err := net.SplitHostPort(a)
		if err != nil {
			log.Printf("firewall: bad allow entry %q", a)
			continue
		}
		rules = append(rules, []string{"-A", "E2B-SANDBOX", "-d", host, "-p", "tcp", "--dport", port, "-j", "RETURN"})
	}
	for _, c := range blockedV4 {
		rules = append(rules, []string{"-A", "E2B-SANDBOX", "-d", c, "-j", "DROP"})
	}
	rules = append(rules, []string{"-A", "E2B-SANDBOX", "-j", "RETURN"})

	// Input chain: sandbox -> host itself
	rules = append(rules,
		[]string{"-A", "E2B-SANDBOX-IN", "-m", "conntrack", "--ctstate", "RELATED,ESTABLISHED", "-j", "ACCEPT"})
	for _, p := range f.relayPorts {
		rules = append(rules, []string{"-A", "E2B-SANDBOX-IN", "-i", f.cfg.Bridge, "-p", "tcp", "--dport", p, "-j", "ACCEPT"})
	}
	rules = append(rules, []string{"-A", "E2B-SANDBOX-IN", "-j", "DROP"})
	for _, r := range rules {
		if err := ipt(r...); err != nil {
			return err
		}
	}

	// Hooks (idempotent: delete then insert at the top)
	for i, b := range bridges {
		hookF := []string{"DOCKER-USER", "-i", b, "-s", subnets[i], "-j", "E2B-SANDBOX"}
		for ipt(append([]string{"-D"}, hookF...)...) == nil {
		}
		if err := ipt(append([]string{"-I"}, hookF...)...); err != nil {
			return err
		}
		hookI := []string{"INPUT", "-i", b, "-j", "E2B-SANDBOX-IN"}
		for ipt(append([]string{"-D"}, hookI...)...) == nil {
		}
		if err := ipt(append([]string{"-I"}, hookI...)...); err != nil {
			return err
		}
	}

	// API port: only from the trusted edge host(s) and loopback.
	if port := apiPort(f.cfg.Listen); port != "" && len(f.apiFrom) > 0 {
		if ipt("-N", "E2B-API") != nil {
			if err := ipt("-F", "E2B-API"); err != nil {
				return err
			}
		}
		rs := [][]string{{"-A", "E2B-API", "-i", "lo", "-j", "RETURN"}}
		for _, src := range f.apiFrom {
			rs = append(rs, []string{"-A", "E2B-API", "-s", src, "-j", "RETURN"})
		}
		rs = append(rs, []string{"-A", "E2B-API", "-j", "DROP"})
		for _, r := range rs {
			if err := ipt(r...); err != nil {
				return err
			}
		}
		hook := []string{"INPUT", "-p", "tcp", "--dport", port, "-j", "E2B-API"}
		for ipt(append([]string{"-D"}, hook...)...) == nil {
		}
		if err := ipt(append([]string{"-I"}, hook...)...); err != nil {
			return err
		}
		// IPv6: match the IPv4 loopback-only policy when the host has global IPv6.
		for exec.Command("ip6tables", "-w", "5", "-D", "INPUT", "-p", "tcp", "--dport", port, "!", "-i", "lo", "-j", "DROP").Run() == nil {
		}
		if out, err := exec.Command("ip6tables", "-w", "5", "-I", "INPUT", "-p", "tcp", "--dport", port, "!", "-i", "lo", "-j", "DROP").CombinedOutput(); err != nil {
			return fmt.Errorf("ip6tables: %v: %s", err, out)
		}
	}
	// Inter-container traffic on the same bridge never hits FORWARD when
	// br_netfilter is off; with icc=false Docker drops it directly.
	log.Printf("firewall: applied (dns=%v allow=%v)", f.dns, f.allow)
	return nil
}

func apiPort(listen string) string {
	_, p, err := net.SplitHostPort(listen)
	if err != nil {
		return ""
	}
	return p
}
