package app

import (
	"context"
	"errors"
	"time"

	"see/internal/lsp"
	"see/internal/operr"
)

// lspRetryBackoffs is the bounded exponential backoff schedule for transient
// LSP annotation RPC failures (3 retries: 500ms, 1s, 2s).
var lspRetryBackoffs = []time.Duration{
	500 * time.Millisecond,
	time.Second,
	2 * time.Second,
}

// lspRetryState tracks bounded retry attempts and an active backoff timer for
// one LSP annotation pipeline. All methods must be called on the UI thread.
type lspRetryState struct {
	attempts int
	gen      uint64
	timer    *time.Timer
}

// reset stops any pending retry timer and clears the attempt counter.
func (r *lspRetryState) reset() {
	r.gen++
	if r.timer != nil {
		r.timer.Stop()
		r.timer = nil
	}
	r.attempts = 0
}

// schedule arms the next bounded retry timer if attempts remain. It returns
// false once the retry budget is exhausted. The callback fn runs on the UI
// thread via post.
func (r *lspRetryState) schedule(post *poster, fn func()) bool {
	if post == nil || r.attempts >= len(lspRetryBackoffs) {
		return false
	}
	delay := lspRetryBackoffs[r.attempts]
	r.attempts++
	r.gen++
	gen := r.gen
	if r.timer != nil {
		r.timer.Stop()
	}
	r.timer = time.AfterFunc(delay, func() {
		post.Post(func() {
			if r.gen != gen {
				return
			}
			r.timer = nil
			fn()
		})
	})
	return true
}

// shouldRetryLSPAnnotation reports whether err is a transient failure worth
// retrying. Canceled contexts and unsupported capabilities are never retried.
func shouldRetryLSPAnnotation(ctx context.Context, err error) bool {
	if err == nil || (ctx != nil && ctx.Err() != nil) {
		return false
	}
	if errors.Is(err, context.Canceled) {
		return false
	}
	var rpc *lsp.Error
	if errors.As(err, &rpc) && rpc.Code == lsp.CodeMethodNotFound {
		return false
	}
	if oe := operr.Classify(err); oe != nil {
		if oe.Kind == operr.Cancelled || oe.Kind == operr.Unsupported || oe.Status == operr.Permanent {
			return false
		}
	}
	return true
}
