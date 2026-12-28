//go:build !linux

package geneva

import (
	"errors"
	"syscall"
)

func markControl(int) func(string, string, syscall.RawConn) error {
	return func(string, string, syscall.RawConn) error { return errors.ErrUnsupported }
}
