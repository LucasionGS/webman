package priv

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/system"

	"github.com/LucasionGS/webman/internal/history"
	"github.com/LucasionGS/webman/internal/progress"
)

// Sudo forwards privileged work to `sudo [-n] <self> __priv`, one process per
// call. Unprivileged reads are tried directly first.
type Sudo struct {
	opts Options
}

// NewSudo creates a Sudo executor.
func NewSudo(opts Options) *Sudo {
	return &Sudo{opts: opts}
}

var _ Executor = (*Sudo)(nil)

// IsRoot implements Executor.
func (s *Sudo) IsRoot() bool { return false }

// NeedsAuth implements Executor (`sudo -n -l <self> __priv`, which also
// succeeds with a NOPASSWD rule for the helper alone).
func (s *Sudo) NeedsAuth(ctx context.Context) bool {
	sudo, err := exec.LookPath("sudo")
	if err != nil {
		return false // the next call reports sudo as missing
	}
	self, err := s.self()
	if err != nil {
		return false
	}
	cmd := exec.CommandContext(ctx, sudo, "-n", "-l", self, HelperCommand)
	return cmd.Run() != nil
}

// AuthCmd implements Executor (`sudo -v`, stdio left for the caller to attach).
func (s *Sudo) AuthCmd() *exec.Cmd {
	return exec.Command("sudo", "-v")
}

// self returns the webman binary the helper runs as.
func (s *Sudo) self() (string, error) {
	if s.opts.Self != "" {
		return s.opts.Self, nil
	}
	p, err := os.Executable()
	if err != nil {
		return "", apperr.Wrap(apperr.General, err, "Could not find the webman binary to run as root.")
	}
	return p, nil
}

// command builds `sudo [-n] <self> __priv` and fills the request's shared fields.
func (s *Sudo) command(ctx context.Context, req *Request) (*exec.Cmd, error) {
	sudo, err := exec.LookPath("sudo")
	if err != nil {
		return nil, apperr.Missing("sudo", s.opts.OS.InstallHint("sudo")).
			WithHint("Install sudo (%s) or run webman as root.", s.opts.OS.InstallHint("sudo"))
	}
	self, err := s.self()
	if err != nil {
		return nil, err
	}
	req.Roots = s.opts.Roots
	req.LogPatterns = s.opts.LogPatterns
	req.User = system.CurrentUser()

	var args []string
	if !s.opts.Interactive {
		args = append(args, "-n")
	}
	args = append(args, self, HelperCommand)
	cmd := exec.CommandContext(ctx, sudo, args...)
	// sudo relays SIGTERM to the helper; SIGKILL would orphan it.
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 5 * time.Second
	return cmd, nil
}

// sudoFailure maps a helper run that produced no response to an error,
// recognising sudo's own refusals in stderr.
func (s *Sudo) sudoFailure(ctx context.Context, stderr string, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	msg := strings.TrimSpace(stderr)
	switch {
	case strings.Contains(msg, "a password is required"),
		strings.Contains(msg, "a terminal is required"),
		strings.Contains(msg, "no tty present"),
		strings.Contains(msg, "no askpass program"):
		return apperr.Sudo("Root access is needed, but sudo asks for a password and there is no terminal to type it in.")
	case strings.Contains(msg, "incorrect password"):
		return apperr.Failed("sudo authentication failed.").WithHint("Run the command again and enter your password.")
	case strings.Contains(msg, "not in the sudoers"),
		strings.Contains(msg, "is not allowed to execute"),
		strings.Contains(msg, "may not run sudo"):
		self, _ := s.self()
		return apperr.Failed("Your user may not run webman as root with sudo.").
			WithDetail(msg).
			WithHint("Ask an administrator to add this sudoers line (it makes webman root-equivalent for you): %s ALL=(root) NOPASSWD: %s %s", system.CurrentUser(), self, HelperCommand)
	}
	e := apperr.Wrap(apperr.General, err, "The privileged helper failed.")
	if msg != "" {
		e.Detail = msg
	}
	return e
}

// responseError rebuilds the error carried in a response frame.
func responseError(resp *Response) error {
	if resp.Error == nil {
		return nil
	}
	e := *resp.Error
	if e.Kind == "" {
		e.Kind = e.Code.String()
	}
	e.Err = errnoErr(resp.Errno)
	return &e
}

// call runs the helper with req on stdin and decodes frames until Done,
// forwarding {"line"} frames to sink. Maps a sudo password failure under -n
// to apperr.Sudo(...) (exit 4).
func (s *Sudo) call(ctx context.Context, req *Request, sink progress.Sink) (*Response, error) {
	cmd, err := s.command(ctx, req)
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	cmd.Stdin = bytes.NewReader(body)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if s.opts.Interactive {
		cmd.Stderr = io.MultiWriter(&stderr, os.Stderr)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, apperr.Wrap(apperr.General, err, "Could not start sudo.")
	}

	var final *Response
	dec := json.NewDecoder(stdout)
	for {
		var resp Response
		if err := dec.Decode(&resp); err != nil {
			break
		}
		if resp.Done {
			final = &resp
			break
		}
		switch {
		case sink == nil:
		case resp.Step != "":
			sink.Step(resp.Step)
		default:
			sink.Output(resp.Line)
		}
	}
	_, _ = io.Copy(io.Discard, stdout)
	waitErr := cmd.Wait()
	if final == nil {
		return nil, s.sudoFailure(ctx, stderr.String(), waitErr)
	}
	return final, responseError(final)
}

// Apply implements Executor.
func (s *Sudo) Apply(ctx context.Context, tx *Transaction) (*Result, error) {
	resp, err := s.call(ctx, &Request{Kind: ReqApply, Transaction: tx}, nil)
	if resp == nil {
		return nil, err
	}
	return resp.Result, err
}

// Run implements Executor.
func (s *Sudo) Run(ctx context.Context, cmd Command, sink progress.Sink) (*CommandOutput, error) {
	resp, err := s.call(ctx, &Request{Kind: ReqRun, Command: &cmd}, progress.Or(sink))
	if resp == nil {
		return nil, err
	}
	return resp.Output, err
}

// denied reports whether err means the current user lacks permission.
func denied(err error) bool {
	return errors.Is(err, fs.ErrPermission)
}

// ReadFile implements Executor.
func (s *Sudo) ReadFile(ctx context.Context, path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if !denied(err) {
		return data, err
	}
	resp, err := s.call(ctx, &Request{Kind: ReqReadFile, Path: path}, nil)
	if err != nil {
		return nil, err
	}
	if resp.Data == nil {
		return []byte{}, nil
	}
	return resp.Data, nil
}

// Stat implements Executor.
func (s *Sudo) Stat(ctx context.Context, path string) (*FileInfo, error) {
	info, err := statPath(path)
	if !denied(err) {
		return info, err
	}
	resp, err := s.call(ctx, &Request{Kind: ReqStat, Path: path}, nil)
	if err != nil {
		return nil, err
	}
	return resp.Info, nil
}

// ReadDir implements Executor.
func (s *Sudo) ReadDir(ctx context.Context, path string) ([]FileInfo, error) {
	infos, err := readDir(path)
	if !denied(err) {
		return infos, err
	}
	resp, err := s.call(ctx, &Request{Kind: ReqReadDir, Path: path}, nil)
	if err != nil {
		return nil, err
	}
	return orEmpty(resp.Infos), nil
}

// Glob implements Executor.
func (s *Sudo) Glob(ctx context.Context, pattern string) ([]string, error) {
	matches, err := globStrict(pattern)
	if !denied(err) {
		return matches, err
	}
	resp, err := s.call(ctx, &Request{Kind: ReqGlob, Pattern: pattern}, nil)
	if err != nil {
		return nil, err
	}
	return orEmpty(resp.Paths), nil
}

// orEmpty turns a nil slice into an empty one.
func orEmpty[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// stream starts the helper for a raw-bytes request (open/follow). Its stdin
// stays open: closing it (or the reader) tells the helper to stop.
func (s *Sudo) stream(ctx context.Context, req *Request) (*helperStream, error) {
	ctx, cancel := context.WithCancel(ctx)
	cmd, err := s.command(ctx, req)
	if err != nil {
		cancel()
		return nil, err
	}
	body, err := json.Marshal(req)
	if err != nil {
		cancel()
		return nil, err
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	hs := &helperStream{s: s, ctx: ctx, cmd: cmd, cancel: cancel, stdin: stdin, stdout: stdout}
	cmd.Stderr = &hs.stderr
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, apperr.Wrap(apperr.General, err, "Could not start sudo.")
	}
	if _, err := stdin.Write(append(body, '\n')); err != nil {
		_ = hs.Close()
		return nil, apperr.Wrap(apperr.General, err, "Could not talk to the privileged helper.")
	}
	hs.out = bufio.NewReaderSize(stdout, 64*1024)
	return hs, nil
}

// helperStream is the reader returned by Sudo.Open and Sudo.Follow. When the
// helper's output ends, its exit status decides between io.EOF and the error
// it reported on stderr.
type helperStream struct {
	s      *Sudo
	ctx    context.Context
	cmd    *exec.Cmd
	cancel context.CancelFunc
	stdin  io.WriteCloser
	stdout io.ReadCloser // closed early so a helper blocked on a full pipe exits at once
	out    *bufio.Reader
	stderr bytes.Buffer
	once   sync.Once
	closed atomic.Bool
	err    error
}

// Read implements io.Reader.
func (h *helperStream) Read(p []byte) (int, error) {
	n, err := h.out.Read(p)
	if err == io.EOF {
		return n, h.finish()
	}
	return n, err
}

// finish waits for the helper and returns io.EOF or its error.
func (h *helperStream) finish() error {
	h.once.Do(func() {
		waitErr := h.cmd.Wait()
		h.cancel()
		h.err = io.EOF
		if waitErr == nil || h.closed.Load() {
			return
		}
		var resp Response
		if json.Unmarshal(bytes.TrimSpace(h.stderr.Bytes()), &resp) == nil && resp.Error != nil {
			h.err = responseError(&resp)
		} else {
			h.err = h.s.sudoFailure(h.ctx, h.stderr.String(), waitErr)
		}
	})
	return h.err
}

// Close stops the helper: its stdin reaches EOF and sudo gets SIGTERM.
func (h *helperStream) Close() error {
	h.closed.Store(true)
	_ = h.stdin.Close()
	_ = h.stdout.Close()
	h.cancel()
	_ = h.finish()
	return nil
}

// Open implements Executor.
func (s *Sudo) Open(ctx context.Context, path string) (io.ReadCloser, error) {
	f, err := os.Open(path)
	if !denied(err) {
		if err != nil {
			return nil, err
		}
		return f, nil
	}
	hs, err := s.stream(ctx, &Request{Kind: ReqOpen, Path: path})
	if err != nil {
		return nil, err
	}
	// Wait for the first byte or the end, so an open error is returned here.
	if _, err := hs.out.Peek(1); err == io.EOF {
		if ferr := hs.finish(); ferr != io.EOF {
			return nil, ferr
		}
	}
	return hs, nil
}

// Follow implements Executor. Closing the reader kills the helper.
func (s *Sudo) Follow(ctx context.Context, path string, offset int64) (io.ReadCloser, error) {
	f, err := os.Open(path)
	if err == nil {
		_ = f.Close()
	}
	if !denied(err) {
		return followFile(ctx, path, offset)
	}
	return s.stream(ctx, &Request{Kind: ReqFollow, Path: path, Offset: offset})
}

// HistoryList implements history.Backend.
func (s *Sudo) HistoryList(ctx context.Context) ([]history.Entry, error) {
	resp, err := s.call(ctx, &Request{Kind: ReqHistList}, nil)
	if err != nil {
		return nil, err
	}
	return orEmpty(resp.Entries), nil
}

// HistoryGet implements history.Backend.
func (s *Sudo) HistoryGet(ctx context.Context, id string) (*history.Detail, error) {
	resp, err := s.call(ctx, &Request{Kind: ReqHistGet, ID: id}, nil)
	if err != nil {
		return nil, err
	}
	return resp.Detail, nil
}

// HistoryRollback implements history.Backend.
func (s *Sudo) HistoryRollback(ctx context.Context, id string) (*history.Entry, error) {
	resp, err := s.call(ctx, &Request{Kind: ReqRollback, ID: id}, nil)
	if err != nil {
		return nil, err
	}
	return resp.Entry, nil
}
