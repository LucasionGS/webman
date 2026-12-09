package logs

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/LucasionGS/webman/internal/apperr"
)

const (
	// tailChunk is how much of a file's end one backwards read fetches (-n N, live tail backlog).
	tailChunk = 256 << 10
	// statsChunk is the backwards read size for time-bounded stats, where much more is read.
	statsChunk = 4 << 20
	// maxChunk caps the doubling read size of scanBackwards.
	maxChunk = 32 << 20
	// maxLine caps the length of one log line; the rest of a longer line is dropped.
	maxLine = 4 << 20
	// defaultLimit is the number of entries Read returns for Query.Limit == 0.
	defaultLimit = 100
)

// parse parses one line of this source's kind.
func (src source) parse(line string, fields bool) Entry {
	var e Entry
	if src.kind == Error {
		e = ParseError(line)
	} else {
		e = src.format.parse(line, fields)
	}
	e.File = src.file.Path
	return e
}

// Read returns the newest q.Limit matching entries in chronological order.
// Reads backwards from the end of the current file when no time filter needs older files.
func (s *Service) Read(ctx context.Context, site string, q Query) ([]Entry, error) {
	c, err := q.Filter.Compile()
	if err != nil {
		return nil, err
	}
	srcs, err := s.sources(ctx, site, q.Kind)
	if err != nil {
		return nil, err
	}
	limit := q.Limit
	if limit == 0 {
		limit = defaultLimit
	}
	out := []Entry{}
	for _, src := range srcs {
		entries, err := s.readSource(ctx, src, c, limit, q.Rotated)
		if err != nil {
			return nil, err
		}
		out = append(out, entries...)
	}
	if len(srcs) > 1 {
		sort.SliceStable(out, func(i, j int) bool { return out[i].Time.Before(out[j].Time) })
	}
	if limit > 0 && len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out, nil
}

// readSource returns the newest matching entries of one log (current file,
// then rotated ones when asked or needed to cover the time filter) in chronological order.
func (s *Service) readSource(ctx context.Context, src source, c *Compiled, limit int, rotated bool) ([]Entry, error) {
	from, _ := c.Bounds()
	var newest []Entry // newest first
	full := func() bool { return limit > 0 && len(newest) >= limit }
	reached := false // saw an entry older than the filter's lower bound

	err := s.scanBackwards(ctx, src.file.Path, tailChunk, func(line string) bool {
		e := src.parse(line, true)
		if e.Parsed && !from.IsZero() && e.Time.Before(from) {
			reached = true
			return false
		}
		if c.Match(&e) {
			newest = append(newest, e)
		}
		return !full()
	})
	if err != nil {
		return nil, err
	}

	if !full() && !reached && (rotated || !from.IsZero()) {
		for _, rf := range s.rotatedFiles(ctx, src) {
			if !from.IsZero() && rf.ModTime.Before(from) {
				break // last written before the window, and so is everything older
			}
			need := 0
			if limit > 0 {
				need = limit - len(newest)
			}
			var matched []Entry // chronological; trimmed to the last `need`
			err := s.scanForward(ctx, rf.Path, func(line string) bool {
				e := src.parse(line, true)
				if e.Parsed && !from.IsZero() && e.Time.Before(from) {
					reached = true
					return true
				}
				if c.Match(&e) {
					matched = append(matched, e)
					if need > 0 && len(matched) >= 2*need {
						matched = slices.Delete(matched, 0, len(matched)-need)
					}
				}
				return true
			})
			if err != nil {
				return nil, err
			}
			if need > 0 && len(matched) > need {
				matched = matched[len(matched)-need:]
			}
			for i := len(matched) - 1; i >= 0; i-- {
				newest = append(newest, matched[i])
			}
			if full() || reached {
				break
			}
		}
	}

	slices.Reverse(newest)
	return newest, nil
}

// Follow streams new matching entries to fn until ctx is cancelled or fn
// returns an error. Only called when the user asked (`-f`, TUI live tail).
// Entries already in the file are not replayed; call Read first for a backlog.
func (s *Service) Follow(ctx context.Context, site string, q Query, fn func(Entry) error) error {
	c, err := q.Filter.Compile()
	if err != nil {
		return err
	}
	srcs, err := s.sources(ctx, site, q.Kind)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	type item struct {
		entry Entry
		err   error
	}
	ch := make(chan item)
	send := func(it item) bool {
		select {
		case ch <- it:
			return true
		case <-ctx.Done():
			return false
		}
	}
	for _, src := range srcs {
		rc, err := s.exec.Follow(ctx, src.file.Path, -1)
		if err != nil {
			return err
		}
		go func() {
			defer rc.Close()
			go func() {
				<-ctx.Done()
				_ = rc.Close() // unblocks the reader below
			}()
			err := eachLine(rc, func(line string) bool {
				e := src.parse(line, true)
				if !c.Match(&e) {
					return true
				}
				return send(item{entry: e})
			})
			if err != nil && ctx.Err() == nil {
				send(item{err: err})
			}
		}()
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case it := <-ch:
			if it.err != nil {
				return it.err
			}
			if err := fn(it.entry); err != nil {
				return err
			}
		}
	}
}

// readRange reads n bytes at off. The executor only offers Open (whole file)
// and Follow (from an offset), so a bounded read is a Follow that is closed
// as soon as n bytes arrived. That works the same for files readable by the
// user and for root-only ones read through sudo.
func (s *Service) readRange(ctx context.Context, path string, off, n int64) ([]byte, error) {
	tctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	rc, err := s.exec.Follow(tctx, path, off)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	buf := make([]byte, n)
	if _, err := io.ReadFull(rc, buf); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, apperr.Wrap(apperr.General, err, "The log file %s changed while it was being read.", path).WithHint("It was probably rotated. Try again.")
	}
	return buf, nil
}

// scanBackwards calls fn with every line of a file, newest first, reading
// from the end until fn returns false. The first read is chunk bytes and each
// following one doubles (up to maxChunk), so a short tail costs a single small
// read while a long scan needs few reads; each read can be a sudo helper process.
func (s *Service) scanBackwards(ctx context.Context, path string, chunk int64, fn func(line string) bool) error {
	fi, err := s.exec.Stat(ctx, path)
	if err != nil {
		return err
	}
	emit := func(b []byte) bool {
		line := strings.TrimRight(string(b), "\r")
		return line == "" || fn(line)
	}
	end := fi.Size
	var tail []byte // start of a line that began in the chunk before the one just read
	for end > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		start := max(0, end-chunk)
		chunk = min(chunk*2, maxChunk)
		data, err := s.readRange(ctx, path, start, end-start)
		if err != nil {
			return err
		}
		buf := append(data, tail...)
		pos := len(buf)
		for {
			i := bytes.LastIndexByte(buf[:pos], '\n')
			if i < 0 {
				break
			}
			if !emit(buf[i+1 : pos]) {
				return nil
			}
			pos = i
		}
		if start == 0 {
			emit(buf[:pos])
			return nil
		}
		tail = nil
		if pos <= maxLine {
			tail = append(tail, buf[:pos]...)
		}
		end = start
	}
	return nil
}

// scanForward calls fn with every line of a file (gzip is decoded by
// extension) from the start, until fn returns false.
func (s *Service) scanForward(ctx context.Context, path string, fn func(line string) bool) error {
	rc, err := s.exec.Open(ctx, path)
	if err != nil {
		return err
	}
	defer rc.Close()
	var r io.Reader = rc
	if strings.HasSuffix(path, ".gz") {
		gz, err := gzip.NewReader(rc)
		if err != nil {
			return apperr.Wrap(apperr.General, err, "Can't decompress %s.", path)
		}
		defer gz.Close()
		r = gz
	}
	n := 0
	return eachLine(r, func(line string) bool {
		if n++; n%8192 == 0 && ctx.Err() != nil {
			return false
		}
		return fn(line)
	})
}

// eachLine calls fn with every non-empty line of r until fn returns false or
// r ends. Lines longer than maxLine are truncated; memory stays bounded.
func eachLine(r io.Reader, fn func(line string) bool) error {
	br := bufio.NewReaderSize(r, 256<<10)
	var long []byte
	for {
		chunk, err := br.ReadSlice('\n')
		if err == bufio.ErrBufferFull {
			if len(long) < maxLine {
				long = append(long, chunk...)
			}
			continue
		}
		if len(long) > 0 {
			if len(long) < maxLine {
				long = append(long, chunk...)
			}
			chunk, long = long, long[:0]
		}
		if line := strings.TrimRight(string(chunk), "\r\n"); line != "" && !fn(line) {
			return nil
		}
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
	}
}
