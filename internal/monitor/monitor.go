// Package monitor collects light resource metrics from a Linux server over
// SSH: one command reads /proc and df, nothing is installed on the server.
package monitor

import (
	"bufio"
	"errors"
	"strconv"
	"strings"
	"time"
)

// Command prints every section the parser needs, separated by markers.
const Command = `LC_ALL=C; export LC_ALL
echo '==stat'; head -n 1 /proc/stat
echo '==mem'; cat /proc/meminfo
echo '==load'; cat /proc/loadavg
echo '==uptime'; cat /proc/uptime
echo '==net'; cat /proc/net/dev
echo '==cpus'; nproc 2>/dev/null || grep -c ^processor /proc/cpuinfo
echo '==df'; df -kP 2>/dev/null
echo '==end'`

// ErrNotLinux is returned when the output has no /proc data.
var ErrNotLinux = errors.New("monitoring needs a Linux server with /proc")

// Disk is one mounted file system.
type Disk struct {
	Mount   string  `json:"mount"`
	Device  string  `json:"device"`
	Total   uint64  `json:"total"`
	Used    uint64  `json:"used"`
	Percent float64 `json:"percent"`
}

// Sample is one set of metrics. Rates are computed against the previous
// sample (zero on the first one).
type Sample struct {
	At            time.Time `json:"at"`
	CPUPercent    float64   `json:"cpu_percent"`
	CPUs          int       `json:"cpus"`
	MemoryTotal   uint64    `json:"memory_total"`
	MemoryUsed    uint64    `json:"memory_used"`
	MemoryPercent float64   `json:"memory_percent"`
	SwapTotal     uint64    `json:"swap_total"`
	SwapUsed      uint64    `json:"swap_used"`
	Load1         float64   `json:"load1"`
	Load5         float64   `json:"load5"`
	Load15        float64   `json:"load15"`
	Processes     int       `json:"processes"`
	UptimeSeconds float64   `json:"uptime_seconds"`
	NetRxBps      float64   `json:"net_rx_bps"`
	NetTxBps      float64   `json:"net_tx_bps"`
	NetRxTotal    uint64    `json:"net_rx_total"`
	NetTxTotal    uint64    `json:"net_tx_total"`
	Disks         []Disk    `json:"disks"`

	cpuTotal, cpuIdle uint64
}

// Parse reads the output of Command. prev (may be nil) is the previous
// sample of the same server, used for CPU and network rates.
func Parse(out string, at time.Time, prev *Sample) (Sample, error) {
	sections := map[string][]string{}
	cur := ""
	sc := bufio.NewScanner(strings.NewReader(out))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "==") {
			cur = strings.TrimPrefix(line, "==")
			continue
		}
		sections[cur] = append(sections[cur], line)
	}
	if len(sections["stat"]) == 0 || len(sections["mem"]) == 0 {
		return Sample{}, ErrNotLinux
	}
	s := Sample{At: at, Disks: []Disk{}}

	// CPU: "cpu  user nice system idle iowait irq softirq steal ..."
	if f := strings.Fields(sections["stat"][0]); len(f) > 4 && f[0] == "cpu" {
		var total uint64
		for i, v := range f[1:] {
			if i >= 8 { // guest time is already part of user time
				break
			}
			n, _ := strconv.ParseUint(v, 10, 64)
			total += n
		}
		idle, _ := strconv.ParseUint(f[4], 10, 64)
		if len(f) > 5 {
			iowait, _ := strconv.ParseUint(f[5], 10, 64)
			idle += iowait
		}
		s.cpuTotal, s.cpuIdle = total, idle
		if prev != nil && total > prev.cpuTotal {
			dt := float64(total - prev.cpuTotal)
			di := float64(idle - min(idle, prev.cpuIdle))
			s.CPUPercent = clampPct(100 * (dt - di) / dt)
		}
	}

	// Memory (kB).
	mem := map[string]uint64{}
	for _, l := range sections["mem"] {
		k, v, ok := strings.Cut(l, ":")
		if !ok {
			continue
		}
		f := strings.Fields(v)
		if len(f) > 0 {
			n, _ := strconv.ParseUint(f[0], 10, 64)
			mem[k] = n * 1024
		}
	}
	s.MemoryTotal = mem["MemTotal"]
	avail, ok := mem["MemAvailable"]
	if !ok { // kernels before 3.14
		avail = mem["MemFree"] + mem["Buffers"] + mem["Cached"]
	}
	if s.MemoryTotal > 0 {
		s.MemoryUsed = s.MemoryTotal - min(avail, s.MemoryTotal)
		s.MemoryPercent = clampPct(100 * float64(s.MemoryUsed) / float64(s.MemoryTotal))
	}
	s.SwapTotal = mem["SwapTotal"]
	s.SwapUsed = s.SwapTotal - min(mem["SwapFree"], s.SwapTotal)

	// Load: "0.10 0.20 0.30 1/234 5678"
	if l := sections["load"]; len(l) > 0 {
		f := strings.Fields(l[0])
		if len(f) >= 4 {
			s.Load1, _ = strconv.ParseFloat(f[0], 64)
			s.Load5, _ = strconv.ParseFloat(f[1], 64)
			s.Load15, _ = strconv.ParseFloat(f[2], 64)
			if _, total, ok := strings.Cut(f[3], "/"); ok {
				s.Processes, _ = strconv.Atoi(total)
			}
		}
	}
	if l := sections["uptime"]; len(l) > 0 {
		if f := strings.Fields(l[0]); len(f) > 0 {
			s.UptimeSeconds, _ = strconv.ParseFloat(f[0], 64)
		}
	}
	if l := sections["cpus"]; len(l) > 0 {
		s.CPUs, _ = strconv.Atoi(strings.TrimSpace(l[0]))
	}

	// Network: sum of all interfaces except loopback.
	for _, l := range sections["net"] {
		name, rest, ok := strings.Cut(l, ":")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		if name == "lo" {
			continue
		}
		f := strings.Fields(rest)
		if len(f) < 9 {
			continue
		}
		rx, _ := strconv.ParseUint(f[0], 10, 64)
		tx, _ := strconv.ParseUint(f[8], 10, 64)
		s.NetRxTotal += rx
		s.NetTxTotal += tx
	}
	if prev != nil {
		if secs := at.Sub(prev.At).Seconds(); secs > 0 {
			if s.NetRxTotal >= prev.NetRxTotal {
				s.NetRxBps = float64(s.NetRxTotal-prev.NetRxTotal) / secs
			}
			if s.NetTxTotal >= prev.NetTxTotal {
				s.NetTxBps = float64(s.NetTxTotal-prev.NetTxTotal) / secs
			}
		}
	}

	// Disks: real devices only (skip tmpfs, overlay, etc.).
	seen := map[string]bool{}
	for i, l := range sections["df"] {
		f := strings.Fields(l)
		if i == 0 || len(f) < 6 || !strings.HasPrefix(f[0], "/dev/") || strings.HasPrefix(f[0], "/dev/loop") {
			continue
		}
		if seen[f[0]] {
			continue // the same device mounted twice (bind mounts)
		}
		seen[f[0]] = true
		total, _ := strconv.ParseUint(f[1], 10, 64)
		used, _ := strconv.ParseUint(f[2], 10, 64)
		d := Disk{Device: f[0], Mount: strings.Join(f[5:], " "), Total: total * 1024, Used: used * 1024}
		if total > 0 {
			d.Percent = clampPct(100 * float64(used) / float64(total))
		}
		s.Disks = append(s.Disks, d)
	}
	return s, nil
}

func clampPct(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}
