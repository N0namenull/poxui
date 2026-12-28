//go:build !linux

package geneva

import (
	"errors"
	"os/exec"
)

func configureProcess(cmd *exec.Cmd)            {}
func terminate(cmd *exec.Cmd, force bool) error { return cmd.Process.Kill() }
func lowerPriority(int) error                   { return errors.ErrUnsupported }
