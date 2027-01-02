// Package childproc bounds transient process memory on small routers.
package childproc

import (
	"os/exec"
	"sync"
)

var launch sync.Mutex

// Start serializes only fork through exec: before exec each child can still
// map the entire daemon. Callers wait independently after the image switch.
func Start(cmd *exec.Cmd) error {
	launch.Lock()
	defer launch.Unlock()
	return cmd.Start()
}
