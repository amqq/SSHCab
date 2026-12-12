package settings

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/amqq/SSHCab/internal/config"
)

// Duration is a time.Duration encoded in JSON as a Go duration string ("10s").
type Duration time.Duration

func (d Duration) D() time.Duration { return time.Duration(d) }

func (d Duration) MarshalJSON() ([]byte, error) {
	return json.Marshal(formatDuration(time.Duration(d)))
}

func (d *Duration) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return fmt.Errorf("must be a duration string like \"30s\" or \"5m\"")
	}
	v, err := time.ParseDuration(s)
	if err != nil {
		return fmt.Errorf("invalid duration %q (use e.g. 30s, 5m, 2h)", s)
	}
	*d = Duration(v)
	return nil
}

// formatDuration prints durations without trailing zero units ("5m" instead of "5m0s").
func formatDuration(d time.Duration) string {
	if d == 0 {
		return "0s"
	}
	for _, u := range []struct {
		unit time.Duration
		s    string
	}{{time.Hour, "h"}, {time.Minute, "m"}, {time.Second, "s"}} {
		if d%u.unit == 0 {
			return fmt.Sprintf("%d%s", d/u.unit, u.s)
		}
	}
	return d.String()
}

// Size is a byte size encoded in JSON as a string ("1MiB").
type Size int64

func (s Size) Int64() int64 { return int64(s) }

func (s Size) MarshalJSON() ([]byte, error) { return json.Marshal(config.ByteSize(s).String()) }

func (s *Size) UnmarshalJSON(b []byte) error {
	var str string
	if err := json.Unmarshal(b, &str); err != nil {
		var n int64
		if err2 := json.Unmarshal(b, &n); err2 != nil {
			return fmt.Errorf("must be a size like \"1MiB\" or \"2GiB\"")
		}
		*s = Size(n)
		return nil
	}
	v, err := config.ParseByteSize(str)
	if err != nil {
		return err
	}
	*s = Size(v)
	return nil
}
