package monitor

import (
	"errors"
	"os/exec"
	"testing"
	"time"
)

const fixture1 = `==stat
cpu  1000 0 500 8000 500 0 0 0 0 0
==mem
MemTotal:        2000000 kB
MemFree:          500000 kB
MemAvailable:    1000000 kB
SwapTotal:       1000000 kB
SwapFree:         750000 kB
==load
0.50 0.40 0.30 2/180 12345
==uptime
3600.50 7000.00
==net
Inter-|   Receive                                                |  Transmit
 face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed
    lo: 999999 10 0 0 0 0 0 0 999999 10 0 0 0 0 0 0
  eth0: 1000000 100 0 0 0 0 0 0 500000 50 0 0 0 0 0 0
==cpus
4
==df
Filesystem     1024-blocks     Used Available Capacity Mounted on
/dev/sda1         10000000  2500000   7500000      25% /
tmpfs               100000        0    100000       0% /run
/dev/sdb1         20000000 10000000  10000000      50% /data disk
/dev/sda1         10000000  2500000   7500000      25% /var/lib/docker/bind
==end
`

const fixture2 = `==stat
cpu  1500 0 700 8500 500 0 0 0 0 0
==mem
MemTotal:        2000000 kB
MemAvailable:    1000000 kB
==load
0.50 0.40 0.30 2/180 12345
==uptime
3605.50 7000.00
==net
  eth0: 1500000 100 0 0 0 0 0 0 1000000 50 0 0 0 0 0 0
==cpus
4
==df
==end
`

func TestParse(t *testing.T) {
	t0 := time.Unix(1000, 0)
	s1, err := Parse(fixture1, t0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if s1.CPUPercent != 0 || s1.CPUs != 4 || s1.Processes != 180 || s1.Load1 != 0.5 {
		t.Fatalf("first sample: %+v", s1)
	}
	if s1.MemoryTotal != 2000000*1024 || s1.MemoryPercent != 50 || s1.SwapUsed != 250000*1024 {
		t.Fatalf("memory: %+v", s1)
	}
	if s1.NetRxTotal != 1000000 || s1.NetTxTotal != 500000 {
		t.Fatalf("network should skip lo: %+v", s1)
	}
	if len(s1.Disks) != 2 || s1.Disks[1].Mount != "/data disk" || s1.Disks[0].Percent != 25 {
		t.Fatalf("disks: %+v", s1.Disks)
	}

	s2, err := Parse(fixture2, t0.Add(5*time.Second), &s1)
	if err != nil {
		t.Fatal(err)
	}
	// total delta 1200 (500 user + 200 system + 500 idle), idle delta 500
	if got := s2.CPUPercent; got < 58.3 || got > 58.4 {
		t.Fatalf("cpu = %v", got)
	}
	if s2.NetRxBps != 100000 || s2.NetTxBps != 100000 {
		t.Fatalf("rates: %v %v", s2.NetRxBps, s2.NetTxBps)
	}
}

func TestParseNotLinux(t *testing.T) {
	if _, err := Parse("==stat\n==mem\n==end\n", time.Now(), nil); !errors.Is(err, ErrNotLinux) {
		t.Fatalf("want ErrNotLinux, got %v", err)
	}
}

// TestCommandOnThisMachine runs the real command locally (Linux CI).
func TestCommandOnThisMachine(t *testing.T) {
	out, err := exec.Command("/bin/sh", "-c", Command).Output()
	if err != nil {
		t.Skip("cannot run locally:", err)
	}
	s1, err := Parse(string(out), time.Now(), nil)
	if err != nil {
		t.Skip("not Linux:", err)
	}
	if s1.MemoryTotal == 0 || s1.CPUs == 0 {
		t.Fatalf("empty sample: %+v", s1)
	}
}
