package ui

import (
	"fmt"
	"strings"
)

// Bar renders a horizontal bar of width cells filled to value/total.
func Bar(value, total, width int) string {
	if total <= 0 || width <= 0 || value <= 0 {
		return ""
	}
	n := max(1, value*width/total)
	return strings.Repeat("█", min(n, width))
}

// Bytes formats a byte count ("1.4 MB").
func Bytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}

// Downsample merges counts into at most n buckets by summing neighbours.
func Downsample(counts []int, n int) []int {
	if n <= 0 || len(counts) <= n {
		return counts
	}
	out := make([]int, n)
	for i, c := range counts {
		out[i*n/len(counts)] += c
	}
	return out
}
