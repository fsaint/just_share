package share

import (
	"errors"
	"strconv"
	"strings"
	"time"
)

// ParseTTL accepts Go durations plus "d" (days) and "w" (weeks) suffixes. Must be > 0.
func ParseTTL(s string) (time.Duration, error) {
	var d time.Duration
	var err error
	switch {
	case strings.HasSuffix(s, "d"), strings.HasSuffix(s, "w"):
		unit := 24 * time.Hour
		if strings.HasSuffix(s, "w") {
			unit *= 7
		}
		var n int
		n, err = strconv.Atoi(s[:len(s)-1])
		d = time.Duration(n) * unit
	default:
		d, err = time.ParseDuration(s)
	}
	if err != nil {
		return 0, errors.New("invalid ttl " + strconv.Quote(s) + ": use e.g. 90m, 24h, 7d, 2w")
	}
	if d <= 0 {
		return 0, errors.New("ttl must be positive")
	}
	return d, nil
}
