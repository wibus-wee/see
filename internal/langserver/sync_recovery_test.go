package langserver

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui/editor"

	"see/internal/lsp"
)

type controllableSyncClient struct {
	mu          sync.Mutex
	openErrFor  map[string]error
	changeErr   error
	calls       []string
	blockChange chan struct{}
	release     <-chan struct{}
}

func (c *controllableSyncClient) Encoding() string    { return lsp.UTF16 }
func (c *controllableSyncClient) HasDefinition() bool { return true }
func (c *controllableSyncClient) DidOpen(uri, _ string, _ int, text string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls = append(c.calls, "open "+uri+" "+text)
	if err := c.openErrFor[uri]; err != nil {
		return err
	}
	return nil
}
func (c *controllableSyncClient) DidChange(uri string, _ int, text string) error {
	if c.blockChange != nil {
		close(c.blockChange)
		<-c.release
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls = append(c.calls, "change "+uri+" "+text)
	return c.changeErr
}
func (c *controllableSyncClient) DidClose(uri string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls = append(c.calls, "close "+uri)
	return nil
}
func (c *controllableSyncClient) Definition(context.Context, string, lsp.Position) ([]lsp.Location, error) {
	return nil, nil
}
func (c *controllableSyncClient) Hover(context.Context, string, lsp.Position) (string, *lsp.Range, error) {
	return "", nil, nil
}
func (c *controllableSyncClient) Shutdown(time.Duration) {}

func (c *controllableSyncClient) gotCalls() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.calls...)
}

func TestFailedDidOpenRemovesDocAndRetriesDidOpen(t *testing.T) {
	const uriA = "file:///a.go"
	c := &controllableSyncClient{
		openErrFor: map[string]error{uriA: errors.New("open failed")},
	}
	s := New(Options{Name: "fake", Start: serving(c, new(int))})
	defer s.StopWait(time.Second)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	client, err := s.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}

	buf := editor.NewBuffer("package a\n")
	if err := s.Sync(ctx, client, uriA, buf.Snapshot()); err == nil {
		t.Fatal("expected DidOpen failure to be returned")
	}
	waitFor(t, func() bool { st, _ := s.Status(); return st == Degraded })

	// Next edit/sync must retry DidOpen, not send DidChange for an unopened doc.
	c.mu.Lock()
	delete(c.openErrFor, uriA)
	c.mu.Unlock()

	buf.Set("package a // updated\n")
	if err := s.Sync(ctx, client, uriA, buf.Snapshot()); err != nil {
		t.Fatalf("retry sync failed: %v", err)
	}
	waitFor(t, func() bool { st, _ := s.Status(); return st == Ready })

	calls := c.gotCalls()
	if len(calls) != 2 || !strings.HasPrefix(calls[0], "open "+uriA) || !strings.HasPrefix(calls[1], "open "+uriA) {
		t.Fatalf("expected two DidOpen calls and zero DidChange calls, got %v", calls)
	}
}

func TestDegradedStaysActiveWhileAnotherDocRemainsFailed(t *testing.T) {
	const uriA = "file:///a.go"
	const uriB = "file:///b.go"
	c := &controllableSyncClient{
		openErrFor: map[string]error{uriA: errors.New("open a failed")},
	}
	s := New(Options{Name: "fake", Start: serving(c, new(int))})
	defer s.StopWait(time.Second)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	client, err := s.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}

	bufA := editor.NewBuffer("package a\n")
	bufB := editor.NewBuffer("package b\n")
	if err := s.Sync(ctx, client, uriA, bufA.Snapshot()); err == nil {
		t.Fatal("expected uriA DidOpen to fail")
	}
	waitFor(t, func() bool { st, _ := s.Status(); return st == Degraded })

	// Succeeding on uriB must NOT clear Degraded while uriA is still failed.
	if err := s.Sync(ctx, client, uriB, bufB.Snapshot()); err != nil {
		t.Fatalf("uriB sync failed: %v", err)
	}
	if st, _ := s.Status(); st != Degraded {
		t.Fatalf("server cleared Degraded prematurely after uriB succeeded: got %v", st)
	}

	// Recovering uriA clears Degraded back to Ready.
	c.mu.Lock()
	delete(c.openErrFor, uriA)
	c.mu.Unlock()
	if err := s.Sync(ctx, client, uriA, bufA.Snapshot()); err != nil {
		t.Fatalf("uriA recovery sync failed: %v", err)
	}
	waitFor(t, func() bool { st, _ := s.Status(); return st == Ready })
}

func TestQueueFullDoesNotRegisterUnopenedDocument(t *testing.T) {
	small := outboxMaxBytes
	outboxMaxBytes = 1 << 10
	defer func() { outboxMaxBytes = small }()

	blocked, release := make(chan struct{}), make(chan struct{})
	c := &controllableSyncClient{blockChange: blocked, release: release}
	s := New(Options{Name: "fake", Start: serving(c, new(int))})
	defer s.StopWait(time.Second)
	defer close(release)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	client, err := s.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	seed := editor.NewBuffer("seed")
	if err := s.Sync(ctx, client, "file:///seed.go", seed.Snapshot()); err != nil {
		t.Fatal(err)
	}
	seed.Set("blocked")
	s.Changed("file:///seed.go", seed.Snapshot())
	select {
	case <-blocked:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	huge := editor.NewBuffer(strings.Repeat("x", 2<<10))
	const droppedURI = "file:///dropped.go"
	if s.Open(client, droppedURI, huge.Snapshot()) {
		t.Fatal("expected queue overflow to reject oversized DidOpen")
	}
	s.mu.Lock()
	_, registered := s.docs[droppedURI]
	s.mu.Unlock()
	if registered {
		t.Fatal("failed enqueue poisoned s.docs with unopened document")
	}
}
