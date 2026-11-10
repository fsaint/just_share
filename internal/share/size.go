package share

import (
	"errors"
	"strconv"
	"strings"
)

// ParseSize parses positive byte sizes like "5GB", "100MB", "512KB" or "1024" (binary units).
func ParseSize(s string) (int64, error) {
	u := strings.ToUpper(strings.TrimSpace(s))
	mult := int64(1)
	for suffix, m := range map[string]int64{"KB": 1 << 10, "MB": 1 << 20, "GB": 1 << 30, "TB": 1 << 40} {
		if strings.HasSuffix(u, suffix) {
			u, mult = strings.TrimSuffix(u, suffix), m
			break
		}
	}
	n, err := strconv.ParseInt(u, 10, 64)
	if err != nil || n <= 0 {
		return 0, errors.New("invalid size " + strconv.Quote(s) + ": use e.g. 100MB or 5GB")
	}
	return n * mult, nil
}
