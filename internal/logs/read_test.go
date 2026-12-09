package logs

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/LucasionGS/webman/internal/priv"
)

// fakeExec serves one in-memory file through the Executor read methods.
type fakeExec struct {
	priv.Executor
	data []byte
}

func (f *fakeExec) Stat(ctx context.Context, path string) (*priv.FileInfo, error) {
	return &priv.FileInfo{Path: path, Size: int64(len(f.data))}, nil
}

func (f *fakeExec) Follow(ctx context.Context, path string, offset int64) (io.ReadCloser, error) {
	return io.NopCloser(bytes.NewReader(f.data[offset:])), nil
}

func (f *fakeExec) Open(ctx context.Context, path string) (io.ReadCloser, error) {
	return io.NopCloser(bytes.NewReader(f.data)), nil
}

func TestScanBackwards(t *testing.T) {
	var lines []string
	for i := 0; i < 40; i++ {
		lines = append(lines, fmt.Sprintf("line %d %s", i, strings.Repeat("x", i%9)))
	}
	tests := []struct {
		name     string
		suffix   string
		chunk    int64
		stopAt   int
		wantFrom int // first expected index (newest) is always 39
	}{
		{"tiny chunks, trailing newline", "\n", 1, 0, 0},
		{"odd chunk", "\n", 7, 0, 0},
		{"chunk bigger than file", "\n", 1 << 20, 0, 0},
		{"no trailing newline", "", 13, 0, 0},
		{"stops early", "\n", 16, 5, 35},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &Service{exec: &fakeExec{data: []byte(strings.Join(lines, "\n") + tt.suffix)}}
			var got []string
			err := s.scanBackwards(context.Background(), "/x", tt.chunk, func(line string) bool {
				got = append(got, line)
				return tt.stopAt == 0 || len(got) < tt.stopAt
			})
			if err != nil {
				t.Fatal(err)
			}
			want := len(lines) - tt.wantFrom
			if tt.stopAt > 0 {
				want = tt.stopAt
			}
			if len(got) != want {
				t.Fatalf("got %d lines, want %d", len(got), want)
			}
			for i, line := range got {
				if line != lines[len(lines)-1-i] {
					t.Fatalf("line %d = %q, want %q", i, line, lines[len(lines)-1-i])
				}
			}
		})
	}
}
