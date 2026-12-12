// Package sysinfo collects static facts about a server (OS, CPU, memory,
// disks, IP addresses) with one SSH command. Nothing is installed on the
// server; every probe tolerates missing tools.
package sysinfo

import (
	"bufio"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

// Command prints every section the parser needs, separated by markers.
const Command = `LC_ALL=C; export LC_ALL
echo '==os'; cat /etc/os-release 2>/dev/null
echo '==uname'; uname -s 2>/dev/null; uname -r 2>/dev/null; uname -m 2>/dev/null
echo '==host'; hostname 2>/dev/null || cat /proc/sys/kernel/hostname 2>/dev/null; hostname -f 2>/dev/null
echo '==virt'; systemd-detect-virt 2>/dev/null
echo '==cpu'; grep -E '^(model name|physical id|Hardware|Model)' /proc/cpuinfo 2>/dev/null
echo '==nproc'; nproc 2>/dev/null || grep -c ^processor /proc/cpuinfo
echo '==mem'; grep -E '^(MemTotal|SwapTotal):' /proc/meminfo 2>/dev/null
echo '==df'; df -kP 2>/dev/null
echo '==ip'; ip -o addr show 2>/dev/null || hostname -I 2>/dev/null
echo '==fib'; cat /proc/net/fib_trie 2>/dev/null
echo '==inet6'; cat /proc/net/if_inet6 2>/dev/null
echo '==tz'; (timedatectl show -p Timezone --value 2>/dev/null || cat /etc/timezone 2>/dev/null || readlink /etc/localtime 2>/dev/null) | head -n 1
echo '==uptime'; cat /proc/uptime 2>/dev/null
echo '==end'`

// Disk is one file system.
type Disk struct {
	Mount  string `json:"mount"`
	Device string `json:"device"`
	FSType string `json:"fs_type,omitempty"`
	Total  uint64 `json:"total"`
	Used   uint64 `json:"used"`
}

// Address is one IP address of a network interface.
type Address struct {
	Interface string `json:"interface"`
	Family    string `json:"family"` // ipv4 | ipv6
	Address   string `json:"address"`
	Prefix    int    `json:"prefix,omitempty"`
	Scope     string `json:"scope,omitempty"`
}

// Info is what the Server Info box shows.
type Info struct {
	OS             string    `json:"os"`
	OSID           string    `json:"os_id"`
	OSVersion      string    `json:"os_version"`
	Kernel         string    `json:"kernel"`
	KernelName     string    `json:"kernel_name"`
	Arch           string    `json:"arch"`
	Hostname       string    `json:"hostname"`
	FQDN           string    `json:"fqdn"`
	Virtualization string    `json:"virtualization"`
	CPUModel       string    `json:"cpu_model"`
	CPUCores       int       `json:"cpu_cores"`
	CPUSockets     int       `json:"cpu_sockets"`
	MemoryTotal    uint64    `json:"memory_total"`
	SwapTotal      uint64    `json:"swap_total"`
	DiskTotal      uint64    `json:"disk_total"`
	DiskUsed       uint64    `json:"disk_used"`
	Disks          []Disk    `json:"disks"`
	Addresses      []Address `json:"addresses"`
	Timezone       string    `json:"timezone"`
	UptimeSeconds  float64   `json:"uptime_seconds"`
	BootedAt       time.Time `json:"booted_at"`
	SSHServer      string    `json:"ssh_server"`
	CollectedAt    time.Time `json:"collected_at"`
}

func sections(out string) map[string][]string {
	m := map[string][]string{}
	cur := ""
	sc := bufio.NewScanner(strings.NewReader(out))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "==") {
			cur = strings.TrimPrefix(line, "==")
			continue
		}
		if strings.TrimSpace(line) != "" {
			m[cur] = append(m[cur], line)
		}
	}
	return m
}

func at(l []string, i int) string {
	if i < len(l) {
		return strings.TrimSpace(l[i])
	}
	return ""
}

// Parse reads the output of Command. sshVersion is the server's SSH
// identification string (e.g. "SSH-2.0-OpenSSH_9.6").
func Parse(out, sshVersion string, now time.Time) Info {
	s := sections(out)
	info := Info{Disks: []Disk{}, Addresses: []Address{}, CollectedAt: now,
		SSHServer: strings.TrimPrefix(strings.TrimPrefix(sshVersion, "SSH-2.0-"), "SSH-1.99-")}

	osr := map[string]string{}
	for _, l := range s["os"] {
		k, v, ok := strings.Cut(l, "=")
		if ok {
			osr[k] = strings.Trim(strings.TrimSpace(v), `"'`)
		}
	}
	info.OS = osr["PRETTY_NAME"]
	if info.OS == "" {
		info.OS = strings.TrimSpace(osr["NAME"] + " " + osr["VERSION"])
	}
	info.OSID, info.OSVersion = osr["ID"], osr["VERSION_ID"]

	u := s["uname"]
	info.KernelName, info.Kernel, info.Arch = at(u, 0), at(u, 1), at(u, 2)
	if info.OS == "" {
		info.OS = info.KernelName
	}
	h := s["host"]
	info.Hostname, info.FQDN = at(h, 0), at(h, 1)
	if info.FQDN == info.Hostname {
		info.FQDN = ""
	}
	if v := at(s["virt"], 0); v != "" && v != "none" {
		info.Virtualization = v
	} else if v == "none" {
		info.Virtualization = "none (physical)"
	}

	sockets := map[string]bool{}
	for _, l := range s["cpu"] {
		k, v, ok := strings.Cut(l, ":")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		switch k {
		case "model name", "Model", "Hardware":
			if info.CPUModel == "" {
				info.CPUModel = strings.Join(strings.Fields(v), " ")
			}
		case "physical id":
			sockets[v] = true
		}
	}
	info.CPUSockets = len(sockets)
	info.CPUCores, _ = strconv.Atoi(at(s["nproc"], 0))

	for _, l := range s["mem"] {
		k, v, _ := strings.Cut(l, ":")
		f := strings.Fields(v)
		if len(f) == 0 {
			continue
		}
		n, _ := strconv.ParseUint(f[0], 10, 64)
		switch k {
		case "MemTotal":
			info.MemoryTotal = n * 1024
		case "SwapTotal":
			info.SwapTotal = n * 1024
		}
	}

	seen := map[string]bool{}
	for i, l := range s["df"] {
		f := strings.Fields(l)
		if i == 0 || len(f) < 6 || !strings.HasPrefix(f[0], "/dev/") || strings.HasPrefix(f[0], "/dev/loop") || seen[f[0]] {
			continue
		}
		seen[f[0]] = true
		total, _ := strconv.ParseUint(f[1], 10, 64)
		used, _ := strconv.ParseUint(f[2], 10, 64)
		d := Disk{Device: f[0], Mount: strings.Join(f[5:], " "), Total: total * 1024, Used: used * 1024}
		info.Disks = append(info.Disks, d)
		info.DiskTotal += d.Total
		info.DiskUsed += d.Used
	}

	info.Addresses = parseAddresses(s["ip"])
	if len(info.Addresses) == 0 { // neither ip nor hostname -I: read /proc
		info.Addresses = append(parseFibTrie(s["fib"]), parseInet6(s["inet6"])...)
	}
	info.Timezone = strings.TrimPrefix(at(s["tz"], 0), "/usr/share/zoneinfo/")
	if strings.Contains(info.Timezone, "zoneinfo/") { // relative symlink like ../usr/share/zoneinfo/UTC
		info.Timezone = info.Timezone[strings.Index(info.Timezone, "zoneinfo/")+len("zoneinfo/"):]
	}
	if f := strings.Fields(at(s["uptime"], 0)); len(f) > 0 {
		info.UptimeSeconds, _ = strconv.ParseFloat(f[0], 64)
		if info.UptimeSeconds > 0 {
			info.BootedAt = now.Add(-time.Duration(info.UptimeSeconds * float64(time.Second))).Truncate(time.Second)
		}
	}
	return info
}

// parseAddresses reads `ip -o addr show` lines such as
//
//	2: eth0    inet 10.0.0.5/24 brd 10.0.0.255 scope global eth0
//
// or, as a fallback, the space-separated output of `hostname -I`.
func parseAddresses(lines []string) []Address {
	out := []Address{}
	for _, l := range lines {
		f := strings.Fields(l)
		if len(f) >= 4 && strings.HasSuffix(f[0], ":") && (f[2] == "inet" || f[2] == "inet6") {
			addr, pfx, _ := strings.Cut(f[3], "/")
			a := Address{Interface: strings.TrimSuffix(f[1], ":"), Family: "ipv4", Address: addr}
			if f[2] == "inet6" {
				a.Family = "ipv6"
			}
			a.Prefix, _ = strconv.Atoi(pfx)
			for i := 4; i+1 < len(f); i++ {
				if f[i] == "scope" {
					a.Scope = f[i+1]
				}
			}
			if a.Interface == "lo" {
				continue
			}
			out = append(out, a)
			continue
		}
		for _, tok := range f { // hostname -I; anything else on the line is not an address
			ip, err := netip.ParseAddr(tok)
			if err != nil {
				continue
			}
			fam := "ipv4"
			if ip.Is6() && !ip.Is4In6() {
				fam = "ipv6"
			}
			out = append(out, Address{Family: fam, Address: tok})
		}
	}
	return out
}

// parseFibTrie returns the local IPv4 addresses from /proc/net/fib_trie:
// an address line ("|-- 10.0.0.5") followed by "/32 host LOCAL".
func parseFibTrie(lines []string) []Address {
	out := []Address{}
	seen := map[string]bool{}
	for i := 0; i+1 < len(lines); i++ {
		l := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(l, "|-- ") {
			continue
		}
		next := strings.Fields(lines[i+1])
		if len(next) < 3 || next[0] != "/32" || next[1] != "host" || next[2] != "LOCAL" {
			continue
		}
		addr := strings.TrimPrefix(l, "|-- ")
		if seen[addr] || strings.HasPrefix(addr, "127.") {
			continue
		}
		seen[addr] = true
		out = append(out, Address{Family: "ipv4", Address: addr, Prefix: 0})
	}
	return out
}

// parseInet6 reads /proc/net/if_inet6:
// "20010db8000000000000000000000010 02 40 00 80 eth0".
func parseInet6(lines []string) []Address {
	out := []Address{}
	for _, l := range lines {
		f := strings.Fields(l)
		if len(f) < 6 || len(f[0]) != 32 || f[5] == "lo" {
			continue
		}
		var b strings.Builder
		for i := 0; i < 32; i += 4 {
			if i > 0 {
				b.WriteByte(':')
			}
			b.WriteString(f[0][i : i+4])
		}
		addr := b.String()
		if ip, err := netip.ParseAddr(addr); err == nil {
			addr = ip.String()
		}
		prefix, _ := strconv.ParseInt(f[2], 16, 32)
		scope := "global"
		switch f[3] {
		case "20":
			scope = "link"
		case "10":
			scope = "host"
		}
		out = append(out, Address{Interface: f[5], Family: "ipv6", Address: addr, Prefix: int(prefix), Scope: scope})
	}
	return out
}
