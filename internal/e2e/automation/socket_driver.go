package automation

import (
	"context"
	"errors"
	"sync"
	"time"
)

// SocketDriver is a lazily connected Driver for one automation socket. It can
// be constructed before the application exists. Lifecycle operations reset it
// when they kill or replace the process, so the next operation dials the new
// process instead of reusing a dead connection.
type SocketDriver struct {
	Path string

	mu         sync.Mutex
	client     *Client
	generation uint64
}

func NewSocketDriver(path string) *SocketDriver {
	return &SocketDriver{Path: path}
}

// Reset drops the current connection. It is safe while another call is in
// flight only when the caller serializes operations, as Runner does.
func (d *SocketDriver) Reset() {
	d.mu.Lock()
	client := d.client
	d.client = nil
	d.generation++
	d.mu.Unlock()
	if client != nil {
		client.Close()
	}
}

func (d *SocketDriver) connect(ctx context.Context) (*Client, error) {
	d.mu.Lock()
	if d.client != nil {
		client := d.client
		d.mu.Unlock()
		return client, nil
	}
	generation := d.generation
	d.mu.Unlock()

	for {
		conn, err := dialAutomation(d.Path)
		if err == nil {
			client := NewClient(conn)
			d.mu.Lock()
			if d.client == nil && d.generation == generation {
				d.client = client
				d.mu.Unlock()
				return client, nil
			}
			current := d.client
			d.mu.Unlock()
			client.Close()
			if current != nil {
				return current, nil
			}
			return nil, errors.New("e2e: automation connection reset while dialing")
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func (d *SocketDriver) invalidate(client *Client) {
	d.mu.Lock()
	if d.client == client {
		d.client = nil
		d.generation++
	}
	d.mu.Unlock()
	client.Close()
}

func (d *SocketDriver) call(ctx context.Context, fn func(ClientDriver) error) error {
	client, err := d.connect(ctx)
	if err != nil {
		return err
	}
	err = fn(ClientDriver{Client: client})
	var remote *RemoteError
	if err != nil && !errors.As(err, &remote) {
		// A transport or deadline failure leaves the connection in an uncertain
		// state. Start the next call cleanly even though response IDs would
		// normally let Client discard a late reply.
		d.invalidate(client)
	}
	return err
}

func (d *SocketDriver) Windows(ctx context.Context) ([]Window, error) {
	var out []Window
	err := d.call(ctx, func(driver ClientDriver) error {
		var err error
		out, err = driver.Windows(ctx)
		return err
	})
	return out, err
}

func (d *SocketDriver) Tree(ctx context.Context, window int) (Tree, error) {
	var out Tree
	err := d.call(ctx, func(driver ClientDriver) error {
		var err error
		out, err = driver.Tree(ctx, window)
		return err
	})
	return out, err
}

func (d *SocketDriver) Act(ctx context.Context, action ActRequest) error {
	return d.call(ctx, func(driver ClientDriver) error {
		return driver.Act(ctx, action)
	})
}

func (d *SocketDriver) Input(ctx context.Context, window int, events []InputEvent) error {
	return d.call(ctx, func(driver ClientDriver) error {
		return driver.Input(ctx, window, events)
	})
}

func (d *SocketDriver) Menu(ctx context.Context, window int, path []string) error {
	return d.call(ctx, func(driver ClientDriver) error {
		return driver.Menu(ctx, window, path)
	})
}

func (d *SocketDriver) Capture(ctx context.Context, window int) (Image, error) {
	var out Image
	err := d.call(ctx, func(driver ClientDriver) error {
		var err error
		out, err = driver.Capture(ctx, window)
		return err
	})
	return out, err
}

func (d *SocketDriver) Idle(ctx context.Context, window int, timeout time.Duration) error {
	return d.call(ctx, func(driver ClientDriver) error {
		return driver.Idle(ctx, window, timeout)
	})
}
