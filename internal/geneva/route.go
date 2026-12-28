package geneva

import (
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"sync"
	"time"
)

// A decision cannot cross a DNS address or protocol boundary.
type Key struct {
	Host string
	Addr netip.AddrPort
}
type Decision struct {
	Path       string
	Observe    bool
	Slot       int
	Generation uint64
}

const (
	runtimeMark = 0x10000000
	probeMark   = 0x12000000
)

func slotMark(index int) int { return runtimeMark + index*0x1000000 }

// The sole scheduler owns replacement. Dialers take references under mu;
// cancellation fences even an in-flight connect before the mark is reused.
type slot struct {
	strategy string
	ctx      context.Context
	cancel   context.CancelFunc
	done     <-chan struct{}
	last     time.Time
	flows    map[*markedConn]struct{}
	dialing  sync.WaitGroup
}
type markedConn struct {
	net.Conn
	once    sync.Once
	release func(bool)
}

func (c *markedConn) close(failed bool) error {
	var err error
	c.once.Do(func() { err = c.Conn.Close(); c.release(failed) })
	return err
}
func (c *markedConn) Close() error { return c.close(false) }
func (c *markedConn) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	if err != nil {
		c.close(true)
	}
	return n, err
}
func (c *markedConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed) {
		c.close(true)
	}
	return n, err
}
func (s *slot) alive() bool {
	if s == nil || s.ctx.Err() != nil {
		return false
	}
	select {
	case <-s.done:
		return false
	default:
		return true
	}
}
func (s *slot) dial(ctx context.Context, k Key, index int) (net.Conn, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(s.ctx, cancel)
	defer stop()
	if !s.alive() {
		return nil, errors.New("Geneva slot retired")
	}
	return markedDial(ctx, k, slotMark(index), 0)
}
