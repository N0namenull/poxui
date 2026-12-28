package geneva

import (
	"context"
	"errors"
	"net"
	"syscall"
	"time"
)

func isReset(err error) bool {
	return errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.ECONNREFUSED)
}
func markedDial(ctx context.Context, k Key, mark, port int) (net.Conn, error) {
	d := net.Dialer{Timeout: 10 * time.Second}
	if mark != 0 {
		d.Control = markControl(mark)
	}
	if port != 0 {
		d.LocalAddr = &net.TCPAddr{Port: port}
	}
	return d.DialContext(ctx, "tcp4", k.Addr.String())
}
