package sysinfo

import (
	"os/exec"
	"testing"
	"time"
)

const fixture = `==os
PRETTY_NAME="Ubuntu 24.04.1 LTS"
NAME="Ubuntu"
VERSION_ID="24.04"
ID=ubuntu
==uname
Linux
6.8.0-45-generic
x86_64
==host
web-1
web-1.example.com
==virt
kvm
==cpu
model name	: Intel(R) Xeon(R)   CPU E5-2680 v4 @ 2.40GHz
physical id	: 0
model name	: Intel(R) Xeon(R)   CPU E5-2680 v4 @ 2.40GHz
physical id	: 1
==nproc
4
==mem
MemTotal:        8000000 kB
SwapTotal:       2000000 kB
==df
Filesystem     1024-blocks     Used Available Capacity Mounted on
/dev/vda1         40000000 10000000  30000000      25% /
tmpfs               100000        0    100000       0% /run
/dev/vdb1         20000000  5000000  15000000      25% /data
==ip
1: lo    inet 127.0.0.1/8 scope host lo\       valid_lft forever preferred_lft forever
2: eth0    inet 203.0.113.10/24 brd 203.0.113.255 scope global eth0\       valid_lft forever
2: eth0    inet6 2001:db8::10/64 scope global \       valid_lft forever
3: docker0    inet 172.17.0.1/16 brd 172.17.255.255 scope global docker0
==tz
Europe/Berlin
==uptime
86400.00 1000.00
==end
`

func TestParse(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	i := Parse(fixture, "SSH-2.0-OpenSSH_9.6p1 Ubuntu-3ubuntu13.5", now)
	checks := map[string]bool{
		"os":       i.OS == "Ubuntu 24.04.1 LTS" && i.OSID == "ubuntu" && i.OSVersion == "24.04",
		"kernel":   i.Kernel == "6.8.0-45-generic" && i.Arch == "x86_64",
		"host":     i.Hostname == "web-1" && i.FQDN == "web-1.example.com",
		"virt":     i.Virtualization == "kvm",
		"cpu":      i.CPUModel == "Intel(R) Xeon(R) CPU E5-2680 v4 @ 2.40GHz" && i.CPUCores == 4 && i.CPUSockets == 2,
		"mem":      i.MemoryTotal == 8000000*1024 && i.SwapTotal == 2000000*1024,
		"disks":    len(i.Disks) == 2 && i.DiskTotal == 60000000*1024 && i.DiskUsed == 15000000*1024,
		"tz":       i.Timezone == "Europe/Berlin",
		"boot":     i.BootedAt.Equal(now.Add(-24 * time.Hour)),
		"ssh":      i.SSHServer == "OpenSSH_9.6p1 Ubuntu-3ubuntu13.5",
		"ips":      len(i.Addresses) == 3 && i.Addresses[0].Address == "203.0.113.10" && i.Addresses[0].Prefix == 24 && i.Addresses[1].Family == "ipv6",
		"loopback": i.Addresses[0].Interface == "eth0",
	}
	for name, ok := range checks {
		if !ok {
			t.Errorf("%s wrong: %+v", name, i)
		}
	}
}

func TestParseHostnameFallbackAndMissingTools(t *testing.T) {
	out := "==os\n==uname\nLinux\n5.10\naarch64\n==ip\n10.0.0.5 fe80::1\n==tz\n../usr/share/zoneinfo/UTC\n==end\n"
	i := Parse(out, "", time.Now())
	if i.OS != "Linux" || len(i.Addresses) != 2 || i.Addresses[1].Family != "ipv6" || i.Timezone != "UTC" {
		t.Fatalf("%+v", i)
	}
}

func TestCommandOnThisMachine(t *testing.T) {
	out, err := exec.Command("/bin/sh", "-c", Command).Output()
	if err != nil {
		t.Skip("cannot run locally:", err)
	}
	i := Parse(string(out), "", time.Now())
	if i.Kernel == "" || i.CPUCores == 0 || i.MemoryTotal == 0 || len(i.Addresses) == 0 || i.Hostname == "" {
		t.Fatalf("empty info: %+v", i)
	}
}

func TestProcFallbacks(t *testing.T) {
	out := `==ip
==fib
Main:
  +-- 0.0.0.0/0 3 0 5
     +-- 127.0.0.0/8 2 0 2
           |-- 127.0.0.1
              /32 host LOCAL
        +-- 172.17.0.0/16 2 0 2
              |-- 172.17.0.0
                 /16 link UNICAST
              |-- 172.17.0.1
                 /32 host LOCAL
Local:
              |-- 172.17.0.1
                 /32 host LOCAL
==inet6
00000000000000000000000000000001 01 80 10 80       lo
20010db8000000000000000000000010 02 40 00 80     eth0
fe800000000000000000000000000001 02 40 20 80     eth0
==end
`
	i := Parse(out, "", time.Now())
	if len(i.Addresses) != 3 || i.Addresses[0].Address != "172.17.0.1" || i.Addresses[1].Address != "2001:db8::10" ||
		i.Addresses[1].Prefix != 64 || i.Addresses[2].Scope != "link" {
		t.Fatalf("%+v", i.Addresses)
	}
}
