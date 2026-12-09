package logs

import (
	"context"
	"math"
	"math/rand"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/LucasionGS/webman/internal/apperr"
)

// Memory bounds for aggregation. A log is processed line by line and nothing
// proportional to its size is kept:
//   - top lists count into a map that is pruned back to topKeepKeys keys
//     (the highest counts survive) whenever it reaches topMaxKeys. Counts of
//     keys that were never pruned are exact; once any pruning happened the
//     lists are approximate and Stats.Truncated is set.
//   - request times go into a fixed size reservoir sample, so percentiles
//     are exact up to reservoirSize requests and a uniform estimate beyond.
//   - the time series keeps one counter per base bucket (one minute for
//     the automatic size), merged into the final bucket size at the end.
const (
	topKeepKeys   = 50_000
	topMaxKeys    = 100_000
	reservoirSize = 100_000
	autoBuckets   = 60     // the automatic bucket size aims for at most this many points
	maxBuckets    = 10_000 // hard cap for explicit bucket sizes
)

// bucketSizes are the automatic time series bucket widths, smallest first.
var bucketSizes = []time.Duration{
	time.Minute, 5 * time.Minute, 10 * time.Minute, 15 * time.Minute, 30 * time.Minute,
	time.Hour, 2 * time.Hour, 3 * time.Hour, 6 * time.Hour, 12 * time.Hour,
	24 * time.Hour, 7 * 24 * time.Hour,
}

// allGroups is the default set of dimensions.
var allGroups = []GroupBy{ByPath, ByIP, ByStatus, ByUA, ByReferer, ByMethod}

// Stats aggregates access log entries.
func (s *Service) Stats(ctx context.Context, site string, q StatsQuery) (*Stats, error) {
	c, err := q.Filter.Compile()
	if err != nil {
		return nil, err
	}
	srcs, err := s.sources(ctx, site, Access)
	if err != nil {
		return nil, err
	}
	for _, g := range q.By {
		if !slicesContains(allGroups, g) {
			return nil, apperr.BadArg("Unknown group %q.", string(g)).WithHint("Use path, ip, status, ua, referer or method.")
		}
	}
	from, to := c.Bounds()
	agg := newAggregator(q)
	for _, src := range srcs {
		hasRT := src.format.HasRequestTime()
		err := s.scanWindow(ctx, src, from, q.Rotated, func(line string) bool {
			e := src.format.parse(line, false)
			if !e.Parsed {
				agg.unparsed++
				return false
			}
			if !from.IsZero() && e.Time.Before(from) {
				return true
			}
			if c.Match(&e) {
				agg.add(&e, hasRT)
			}
			return false
		})
		if err != nil {
			return nil, err
		}
	}

	now := time.Now()
	st := agg.finish(site, from, to, now, q.Bucket)
	st.ErrorLevels = s.errorLevels(ctx, site, from, to)
	return st, nil
}

// errorLevels counts error log lines per level inside the window. It is best
// effort: a missing or unreadable error log yields nil instead of an error.
func (s *Service) errorLevels(ctx context.Context, site string, from, to time.Time) map[string]int {
	srcs, err := s.sources(ctx, site, Error)
	if err != nil {
		return nil
	}
	levels := map[string]int{}
	for _, src := range srcs {
		_ = s.scanWindow(ctx, src, from, false, func(line string) bool {
			e := ParseError(line)
			if !e.Parsed {
				return false
			}
			if !from.IsZero() && e.Time.Before(from) {
				return true
			}
			if to.IsZero() || !e.Time.After(to) {
				levels[e.Level]++
			}
			return false
		})
	}
	if len(levels) == 0 {
		return nil
	}
	return levels
}

// scanWindow feeds the lines of one log to visit, newest part first when the
// window has a lower bound (so old data is never read), whole file otherwise.
// visit returns true when it saw an entry older than the window, which ends
// the scan. Rotated files are read when asked, or when the window reaches
// back past the current file.
func (s *Service) scanWindow(ctx context.Context, src source, from time.Time, rotated bool, visit func(line string) (older bool)) error {
	reached := false
	var err error
	if from.IsZero() {
		err = s.scanForward(ctx, src.file.Path, func(line string) bool {
			visit(line)
			return true
		})
	} else {
		err = s.scanBackwards(ctx, src.file.Path, statsChunk, func(line string) bool {
			if visit(line) {
				reached = true
				return false
			}
			return true
		})
	}
	if err != nil || reached || (!rotated && from.IsZero()) {
		return err
	}
	for _, rf := range s.rotatedFiles(ctx, src) {
		if !from.IsZero() && rf.ModTime.Before(from) {
			break
		}
		err := s.scanForward(ctx, rf.Path, func(line string) bool {
			if visit(line) {
				reached = true
			}
			return true
		})
		if err != nil {
			return err
		}
		if reached {
			break
		}
	}
	return nil
}

// aggregator accumulates stats one entry at a time.
type aggregator struct {
	groups   map[GroupBy]*counter
	top      int
	baseSec  int64 // width of the counting buckets in seconds
	explicit time.Duration

	total, unparsed int
	bytes           int64
	s2, s3, s4, s5  int
	bots            int

	rtN       int
	rtSum     float64
	reservoir []float64
	rtSeen    int
	rng       *rand.Rand

	buckets  map[int64]bucketCount
	min, max time.Time
}

type bucketCount struct{ n, e5 int }

func newAggregator(q StatsQuery) *aggregator {
	a := &aggregator{
		groups:  map[GroupBy]*counter{},
		top:     q.Top,
		baseSec: 60,
		buckets: map[int64]bucketCount{},
		rng:     rand.New(rand.NewSource(1)),
	}
	if a.top <= 0 {
		a.top = 10
	}
	if q.Bucket > 0 {
		a.explicit = q.Bucket
		a.baseSec = max(int64(q.Bucket/time.Second), 1)
	}
	by := q.By
	if len(by) == 0 {
		by = allGroups
	}
	for _, g := range by {
		a.groups[g] = &counter{counts: map[string]int{}}
	}
	return a
}

var statusKeys [600]string

func statusKey(status int) string {
	if status < 0 || status >= len(statusKeys) {
		return strconv.Itoa(status)
	}
	if statusKeys[status] == "" {
		statusKeys[status] = strconv.Itoa(status)
	}
	return statusKeys[status]
}

// add counts one parsed entry. hasRT says the format logs $request_time.
func (a *aggregator) add(e *Entry, hasRT bool) {
	a.total++
	a.bytes += e.BytesSent
	switch {
	case e.Status >= 200 && e.Status < 300:
		a.s2++
	case e.Status >= 300 && e.Status < 400:
		a.s3++
	case e.Status >= 400 && e.Status < 500:
		a.s4++
	case e.Status >= 500 && e.Status < 600:
		a.s5++
	}
	if e.Bot {
		a.bots++
	}
	if hasRT {
		a.rtN++
		a.rtSum += e.RequestTime
		a.sample(e.RequestTime)
	}
	if a.min.IsZero() || e.Time.Before(a.min) {
		a.min = e.Time
	}
	if e.Time.After(a.max) {
		a.max = e.Time
	}
	key := e.Time.Unix() / a.baseSec
	bc := a.buckets[key]
	bc.n++
	if e.Status >= 500 && e.Status < 600 {
		bc.e5++
	}
	a.buckets[key] = bc

	for g, ctr := range a.groups {
		switch g {
		case ByPath:
			ctr.add(e.Path)
		case ByIP:
			ctr.add(e.RemoteAddr)
		case ByStatus:
			ctr.add(statusKey(e.Status))
		case ByUA:
			ctr.add(e.UserAgent)
		case ByReferer:
			ctr.add(e.Referer)
		case ByMethod:
			ctr.add(e.Method)
		}
	}
}

// sample adds v to the reservoir (algorithm R).
func (a *aggregator) sample(v float64) {
	a.rtSeen++
	if len(a.reservoir) < reservoirSize {
		a.reservoir = append(a.reservoir, v)
		return
	}
	if j := a.rng.Intn(a.rtSeen); j < reservoirSize {
		a.reservoir[j] = v
	}
}

// finish builds the Stats. from/to are the filter bounds (zero = open) and
// bucket the explicit bucket size (0 = automatic).
func (a *aggregator) finish(site string, from, to, now time.Time, bucket time.Duration) *Stats {
	st := &Stats{
		Site: site, Total: a.total, Unparsed: a.unparsed, BytesSent: a.bytes,
		Status2xx: a.s2, Status3xx: a.s3, Status4xx: a.s4, Status5xx: a.s5, Bots: a.bots,
		Top: map[GroupBy][]Count{}, Series: []Bucket{},
	}
	if a.rtN > 0 {
		st.AvgRequestTime = a.rtSum / float64(a.rtN)
		sorted := append([]float64(nil), a.reservoir...)
		sort.Float64s(sorted)
		st.P50RequestTime = Percentile(sorted, 50)
		st.P95RequestTime = Percentile(sorted, 95)
		st.P99RequestTime = Percentile(sorted, 99)
	}
	for g, ctr := range a.groups {
		st.Top[g] = ctr.top(a.top, a.total)
		st.Truncated = st.Truncated || ctr.pruned
	}

	lo, hi := from, to
	if lo.IsZero() {
		lo = a.min
	}
	if hi.IsZero() {
		hi = a.max
		if !from.IsZero() {
			hi = now
		}
	}
	if !a.max.IsZero() && a.max.After(hi) {
		hi = a.max
	}
	st.From, st.To = lo, hi
	if a.total == 0 {
		return st
	}
	size := bucket
	if size <= 0 {
		size = AutoBucket(hi.Sub(lo))
	} else if span := hi.Sub(lo); span/size > maxBuckets {
		size = (span/maxBuckets + time.Second).Truncate(time.Second)
	}
	st.BucketSeconds = int(size / time.Second)
	st.Series = buildSeries(a.buckets, a.baseSec, lo, hi, size)
	return st
}

// counter counts occurrences of keys with bounded memory (see the constants above).
type counter struct {
	counts map[string]int
	pruned bool
}

func (c *counter) add(key string) {
	if key == "" {
		return
	}
	if n, ok := c.counts[key]; ok {
		c.counts[key] = n + 1
		return
	}
	c.counts[strings.Clone(key)] = 1 // don't keep the whole log line alive through a substring
	if len(c.counts) >= topMaxKeys {
		c.prune()
	}
}

// prune keeps the topKeepKeys most counted keys.
func (c *counter) prune() {
	type kv struct {
		key string
		n   int
	}
	all := make([]kv, 0, len(c.counts))
	for k, n := range c.counts {
		all = append(all, kv{k, n})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].n > all[j].n })
	for _, e := range all[topKeepKeys:] {
		delete(c.counts, e.key)
	}
	c.pruned = true
}

// top returns the n most counted keys; percent is relative to total.
func (c *counter) top(n, total int) []Count {
	out := make([]Count, 0, len(c.counts))
	for k, v := range c.counts {
		out = append(out, Count{Key: k, Count: v})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Key < out[j].Key
	})
	if len(out) > n {
		out = out[:n]
	}
	for i := range out {
		if total > 0 {
			out[i].Percent = math.Round(float64(out[i].Count)/float64(total)*1000) / 10
		}
	}
	return out
}

// Percentile returns the p-th percentile (0-100, nearest rank) of an ascending sorted sample; 0 for an empty one.
func Percentile(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	rank := int(math.Ceil(p / 100 * float64(len(sorted))))
	return sorted[min(max(rank, 1), len(sorted))-1]
}

// AutoBucket picks the smallest standard bucket width that keeps a time
// span within about 60 points.
func AutoBucket(span time.Duration) time.Duration {
	for _, b := range bucketSizes {
		if span/b <= autoBuckets {
			return b
		}
	}
	return bucketSizes[len(bucketSizes)-1]
}

// buildSeries merges counts (keyed by unix time / baseSec) into buckets of
// the given width and returns every bucket from lo to hi, empty ones included.
// Buckets are aligned to multiples of their width since the Unix epoch.
func buildSeries(counts map[int64]bucketCount, baseSec int64, lo, hi time.Time, size time.Duration) []Bucket {
	sec := max(int64(size/time.Second), 1)
	merged := map[int64]bucketCount{}
	for k, v := range counts {
		nk := k * baseSec / sec
		m := merged[nk]
		m.n += v.n
		m.e5 += v.e5
		merged[nk] = m
	}
	first, last := lo.Unix()/sec, hi.Unix()/sec
	out := make([]Bucket, 0, last-first+1)
	for k := first; k <= last; k++ {
		m := merged[k]
		out = append(out, Bucket{Start: time.Unix(k*sec, 0).In(lo.Location()), Count: m.n, Status5xx: m.e5})
	}
	return out
}

// sparkLevels are the bars of Sparkline, lowest first.
var sparkLevels = []rune("▁▂▃▄▅▆▇█")

// Sparkline renders counts as a one line bar chart. Zero is the lowest bar
// and the highest count is the full bar.
func Sparkline(counts []int) string {
	peak := 0
	for _, n := range counts {
		peak = max(peak, n)
	}
	var b strings.Builder
	for _, n := range counts {
		level := 0
		if peak > 0 && n > 0 {
			level = max(1, int(math.Ceil(float64(n)*float64(len(sparkLevels)-1)/float64(peak))))
		}
		b.WriteRune(sparkLevels[min(level, len(sparkLevels)-1)])
	}
	return b.String()
}

func slicesContains[T comparable](list []T, v T) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}
