package priv

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"sync"

	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/progress"
	"github.com/LucasionGS/webman/internal/system"
)

// HelperCommand is the hidden subcommand name the Sudo executor invokes.
const HelperCommand = "__priv"

// ServeHelper is the body of `webman __priv`: it must run as root (else exit
// 4), reads one Request from stdin, executes it with a Local executor, writes
// Response frames (or raw bytes for open/follow) to stdout and returns the
// process exit code (apperr.CodeOf of the error, 0 on success).
//
// Everything in the request comes from the unprivileged caller and is
// validated here: paths and roots by the policy, commands by the allowlist
// and argument rules. History settings never come from the request.
func ServeHelper(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer) int {
	var mu sync.Mutex
	enc := json.NewEncoder(stdout)
	enc.SetEscapeHTML(false)
	send := func(r *Response) {
		mu.Lock()
		defer mu.Unlock()
		_ = enc.Encode(r)
	}
	fail := func(w io.Writer, err error) int {
		resp := &Response{Done: true, Error: apperr.From(err), Errno: errno(err)}
		if w == stdout {
			send(resp)
		} else {
			_ = json.NewEncoder(w).Encode(resp)
		}
		return int(apperr.CodeOf(err))
	}

	if !system.IsRoot() {
		return fail(stdout, apperr.Sudo("The webman helper must run as root."))
	}
	var req Request
	dec := json.NewDecoder(stdin)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return fail(stdout, apperr.Wrap(apperr.BadArgs, err, "Invalid helper request."))
	}

	l := NewLocal(Options{
		Roots:       req.Roots,
		LogPatterns: req.LogPatterns,
		OS:          system.DetectOS(),
	})
	l.helper = true
	// sudo sets SUDO_USER itself; the caller's claim is only a fallback.
	l.user = os.Getenv("SUDO_USER")
	if l.user == "" {
		l.user = req.User
	}
	if l.user == "" {
		l.user = "root"
	}

	switch req.Kind {
	case ReqOpen, ReqFollow:
		return serveStream(ctx, l, &req, stdin, stdout, stderr, fail)
	}

	resp := &Response{Done: true}
	var err error
	switch req.Kind {
	case ReqApply:
		resp.Result, err = l.Apply(ctx, req.Transaction)
	case ReqRun:
		if req.Command == nil {
			err = apperr.BadArg("Missing command.")
			break
		}
		resp.Output, err = l.Run(ctx, *req.Command, progress.Funcs{
			OnOutput: func(line string) { send(&Response{Line: line}) },
		})
	case ReqReadFile:
		resp.Data, err = l.ReadFile(ctx, req.Path)
	case ReqStat:
		resp.Info, err = l.Stat(ctx, req.Path)
	case ReqReadDir:
		resp.Infos, err = l.ReadDir(ctx, req.Path)
	case ReqGlob:
		resp.Paths, err = l.Glob(ctx, req.Pattern)
	case ReqHistList:
		resp.Entries, err = l.HistoryList(ctx)
	case ReqHistGet:
		resp.Detail, err = l.HistoryGet(ctx, req.ID)
	case ReqRollback:
		resp.Entry, err = l.HistoryRollback(ctx, req.ID)
	case ReqSelfUpdate:
		if req.Transaction != nil || req.Command != nil || req.Path != "" || req.Pattern != "" || req.ID != "" {
			err = apperr.BadArg("A self-update request takes only a tag.")
			break
		}
		resp.Update, err = l.SelfUpdate(ctx, req.Tag, progress.Funcs{
			OnStep: func(msg string) { send(&Response{Step: msg}) },
		})
	default:
		err = apperr.BadArg("Unknown helper request %q.", req.Kind)
	}
	if err != nil {
		resp.Error = apperr.From(err)
		resp.Errno = errno(err)
	}
	send(resp)
	return int(apperr.CodeOf(err))
}

// serveStream writes a file's raw bytes (open) or its appended bytes until
// cancelled (follow). Errors go to stderr as one Response. A follow ends when
// the caller closes stdin or the context is cancelled.
func serveStream(ctx context.Context, l *Local, req *Request, stdin io.Reader, stdout, stderr io.Writer, fail func(io.Writer, error) int) int {
	var r io.ReadCloser
	var err error
	if req.Kind == ReqOpen {
		r, err = l.Open(ctx, req.Path)
	} else {
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		defer cancel()
		go func() {
			_, _ = io.Copy(io.Discard, stdin)
			cancel()
		}()
		r, err = l.Follow(ctx, req.Path, req.Offset)
	}
	if err != nil {
		return fail(stderr, err)
	}
	defer r.Close()
	if _, err := io.Copy(stdout, r); err != nil && ctx.Err() == nil {
		return fail(stderr, err)
	}
	return 0
}
