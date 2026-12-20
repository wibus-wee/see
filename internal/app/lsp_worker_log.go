package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"see/internal/langserver"
	"see/internal/logs"
	"see/internal/operr"
)

const lspWorkerLogCooldown = 30 * time.Second

type lspWorkerLogKey struct {
	server  string
	feature string
	kind    operr.Kind
}

type lspWorkerLogBucket struct {
	lastLogged time.Time
	suppressed int
}

// lspWorkerLogger rate-limits background LSP worker failure entries per
// (server, feature, kind) within a 30-second cooldown window. Its zero value
// is ready to use and safe for concurrent calls from worker goroutines.
type lspWorkerLogger struct {
	mu      sync.Mutex
	buckets map[lspWorkerLogKey]*lspWorkerLogBucket
	now     func() time.Time
}

func (l *lspWorkerLogger) currentTime() time.Time {
	if l.now != nil {
		return l.now()
	}
	return time.Now()
}

func (l *lspWorkerLogger) log(store *logs.Store, server, feature string, err error) bool {
	if err == nil || store == nil {
		return false
	}
	if errors.Is(err, context.Canceled) {
		return false
	}
	oe := operr.Classify(err)
	if oe == nil || oe.Kind == operr.Cancelled {
		return false
	}
	if server == "" {
		server = "lsp"
	}

	now := l.currentTime()
	key := lspWorkerLogKey{
		server:  server,
		feature: feature,
		kind:    oe.Kind,
	}

	l.mu.Lock()
	if l.buckets == nil {
		l.buckets = make(map[lspWorkerLogKey]*lspWorkerLogBucket)
	}
	b, ok := l.buckets[key]
	if ok && now.Sub(b.lastLogged) < lspWorkerLogCooldown {
		b.suppressed++
		l.mu.Unlock()
		return false
	}
	suppressed := 0
	if ok {
		suppressed = b.suppressed
		b.suppressed = 0
		b.lastLogged = now
	} else {
		l.buckets[key] = &lspWorkerLogBucket{lastLogged: now}
	}
	l.mu.Unlock()

	msg := oe.DiagnosticString()
	if feature != "" {
		msg = feature + ": " + msg
	}
	if suppressed > 0 {
		msg += fmt.Sprintf(" (%d similar suppressed)", suppressed)
	}
	store.Add(slog.LevelWarn, server, msg)
	return true
}

func (a *App) logLSPWorkerError(server *langserver.Server, feature string, err error) {
	if a == nil {
		return
	}
	name := ""
	if server != nil {
		name = server.Name()
	}
	a.lspWorkerLog.log(&a.logs, name, feature, err)
}
