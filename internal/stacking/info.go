package stacking

import (
	"strconv"
	"strings"

	"github.com/hawawa4/eirin/internal/fits"
)

// ReadStackInfo reads what a stack's header says about it (header only).
func ReadStackInfo(path string) (StackInfo, error) {
	h, err := fits.ReadFITSHeader(path)
	if err != nil {
		return StackInfo{}, err
	}
	return StackInfoOf(h), nil
}

// StackInfoOf is ReadStackInfo for a header already read.
func StackInfoOf(h *fits.FITSHeader) StackInfo {
	return StackInfo{
		Object:     h.Object,
		Telescope:  h.Telescope,
		Creator:    extraString(h.Extra, "CREATOR"),
		Instrument: h.Instrument,
		Filter:     h.Filter,
		ExpTime:    h.ExpTime,
		DateObs:    h.DateObs,
		StackCount: int(extraFloat(h.Extra, "STACKCNT", "NCOMBINE")),
		Livetime:   extraFloat(h.Extra, "LIVETIME"),
	}
}

func extraFloat(extra map[string]any, keys ...string) float64 {
	for _, k := range keys {
		switch v := extra[k].(type) {
		case int:
			return float64(v)
		case int64:
			return float64(v)
		case float64:
			return v
		case float32:
			return float64(v)
		case string:
			if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
				return f
			}
		}
	}
	return 0
}

func extraString(extra map[string]any, key string) string {
	if s, ok := extra[key].(string); ok {
		return strings.TrimSpace(s)
	}
	return ""
}
