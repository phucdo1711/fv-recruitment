package aggregator

import (
	"bytes"
	"fmt"
)

// Overflow detection constants for uint64 parsing.
const (
	maxUint64      = ^uint64(0)
	maxUint64Div10 = maxUint64 / 10
	maxUint64Mod10 = maxUint64 % 10
)

// splitFields splits a CSV line by commas into dst, returning sub-slices of the original line.
// Pass a pre-allocated dst to avoid allocation on every call.
func splitFields(line []byte, dst [][]byte) [][]byte {
	dst = dst[:0]
	for {
		idx := bytes.IndexByte(line, ',')
		if idx < 0 {
			dst = append(dst, line)
			return dst
		}
		dst = append(dst, line[:idx])
		line = line[idx+1:]
	}
}

// internString deduplicates campaign_id strings to avoid repeated allocation.
func internString(pool map[string]string, b []byte) string {
	if s, ok := pool[string(b)]; ok {
		return s
	}
	s := string(b)
	pool[s] = s
	return s
}

// trimNewline strips trailing \n and \r bytes.
func trimNewline(b []byte) []byte {
	for len(b) > 0 && (b[len(b)-1] == '\n' || b[len(b)-1] == '\r') {
		b = b[:len(b)-1]
	}
	return b
}

// parseUintBytes parses a uint64 directly from a byte slice without string conversion.
// Returns false on empty input, non-digit characters, or overflow.
func parseUintBytes(b []byte) (uint64, bool) {
	if len(b) == 0 {
		return 0, false
	}
	var n uint64
	for _, c := range b {
		if c < '0' || c > '9' {
			return 0, false
		}
		d := uint64(c - '0')
		if n > maxUint64Div10 || (n == maxUint64Div10 && d > maxUint64Mod10) {
			return 0, false
		}
		n = n*10 + d
	}
	return n, true
}

// parseSpendCents parses a decimal spend value (e.g. "45.50") into integer cents (4550).
// Supports 0, 1, or 2 fractional digits. This avoids all floating point accumulation errors
// by keeping spend as an exact integer throughout aggregation.
func parseSpendCents(b []byte) (uint64, bool) {
	if len(b) == 0 {
		return 0, false
	}

	dotIdx := bytes.IndexByte(b, '.')
	if dotIdx < 0 {
		// No decimal point: "45" → 4500
		n, ok := parseUintBytes(b)
		if !ok || n > maxUint64/100 {
			return 0, false
		}
		return n * 100, true
	}

	// Parse integer part
	var intVal uint64
	if dotIdx > 0 {
		var ok bool
		intVal, ok = parseUintBytes(b[:dotIdx])
		if !ok || intVal > maxUint64/100 {
			return 0, false
		}
	}

	// Parse fractional part (0-2 digits)
	fracPart := b[dotIdx+1:]
	var fracVal uint64
	switch len(fracPart) {
	case 0:
		fracVal = 0
	case 1:
		d, ok := parseUintBytes(fracPart)
		if !ok {
			return 0, false
		}
		fracVal = d * 10
	case 2:
		d, ok := parseUintBytes(fracPart)
		if !ok {
			return 0, false
		}
		fracVal = d
	default:
		return 0, false
	}

	return intVal*100 + fracVal, true
}

// formatSpendCents formats integer cents as a dollar string with exactly 2 decimal places.
// This is exact — no floating point involved.
func formatSpendCents(cents uint64) string {
	return fmt.Sprintf("%d.%02d", cents/100, cents%100)
}

// parseHeader maps CSV header columns to their indices.
func parseHeader(headerLine []byte) (columnIndices, error) {
	fields := bytes.Split(headerLine, []byte(","))

	idx := make(map[string]int, len(fields))
	for i, field := range fields {
		idx[string(bytes.TrimSpace(field))] = i
	}

	required := []string{"campaign_id", "date", "impressions", "clicks", "spend", "conversions"}
	for _, req := range required {
		if _, ok := idx[req]; !ok {
			return columnIndices{}, fmt.Errorf("missing required column: %s", req)
		}
	}

	maxIdx := 0
	for _, v := range idx {
		if v > maxIdx {
			maxIdx = v
		}
	}

	return columnIndices{
		campaignID:  idx["campaign_id"],
		impressions: idx["impressions"],
		clicks:      idx["clicks"],
		spend:       idx["spend"],
		conversions: idx["conversions"],
		numCols:     maxIdx + 1,
	}, nil
}
