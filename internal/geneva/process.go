package geneva

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/n0namenull/poxui/internal/childproc"
)

var errProtocol = errors.New("invalid Geneva protocol")

// runtimeCLI owns the private image until all its processes have exited.
type runtimeCLI struct {
	path string
	mu   sync.Mutex
	pids map[int]bool
}

func materialize(ctx context.Context) (*runtimeCLI, error) {
	if len(payload) == 0 {
		return nil, errors.ErrUnsupported
	}
	dir, err := os.MkdirTemp("/tmp", "poxui-")
	if err != nil {
		return nil, err
	}
	c := &runtimeCLI{path: filepath.Join(dir, "geneva")}
	success := false
	defer func() {
		if !success {
			c.remove()
		}
	}()
	if err = os.WriteFile(c.path+".tmp", payload, 0500); err != nil {
		return nil, err
	}
	if err = os.Rename(c.path+".tmp", c.path); err != nil {
		return nil, err
	}
	var v struct {
		Version, OS string
		Proto       int
		Features    []string
	}
	if err = c.query(ctx, &v, "version", "--json"); err != nil {
		return nil, err
	}
	if v.Version != "2.0.5" || v.OS != "linux" || v.Proto != 1 {
		return nil, errProtocol
	}
	for _, f := range []string{"nfqueue", "external_workers", "firewall_none_eval"} {
		if !slices.Contains(v.Features, f) {
			return nil, errProtocol
		}
	}
	success = true
	return c, nil
}
func (c *runtimeCLI) remove() { _ = os.RemoveAll(filepath.Dir(c.path)) }
func (c *runtimeCLI) children() []int {
	c.mu.Lock()
	defer c.mu.Unlock()
	var pids []int
	for p := range c.pids {
		pids = append(pids, p)
	}
	slices.Sort(pids)
	return pids
}

// Drain stderr concurrently, never forwarding child diagnostics into user logs.
type tail []byte

func (t *tail) Write(b []byte) (int, error) {
	n := len(b)
	const limit = 8192
	if n >= limit {
		*t = append((*t)[:0], b[n-limit:]...)
	} else {
		if over := len(*t) + n - limit; over > 0 {
			*t = (*t)[:copy(*t, (*t)[over:])]
		}
		*t = append(*t, b...)
	}
	return n, nil
}
func (c *runtimeCLI) query(ctx context.Context, out any, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	got := false
	err := c.run(ctx, args, func(line []byte, _ io.Writer) error {
		if got || json.Unmarshal(line, out) != nil {
			return errProtocol
		}
		got = true
		return nil
	})
	if err == nil && !got {
		return errProtocol
	}
	return err
}

// run owns the pipes and Wait. Terminate the whole process group when the
// context expires, including if stdout is blocked or a descriptor was inherited.
func (c *runtimeCLI) run(parent context.Context, args []string, handle func([]byte, io.Writer) error) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.path, args...)
	cmd.Env = []string{"LC_ALL=C"}
	configureProcess(cmd)
	var stderr tail
	cmd.Stderr = &stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	defer out.Close()
	finished := make(chan struct{})
	cmd.Cancel = func() error {
		in.Close()
		err := terminate(cmd, false)
		go func() {
			select {
			case <-finished:
			case <-time.After(time.Second):
				terminate(cmd, true)
				out.Close()
			}
		}()
		return err
	}
	cmd.WaitDelay = time.Second
	if err = childproc.Start(cmd); err != nil {
		return err
	}
	pid := cmd.Process.Pid
	c.mu.Lock()
	if c.pids == nil {
		c.pids = make(map[int]bool)
	}
	c.pids[pid] = true
	c.mu.Unlock()
	if args[0] == "eval" || args[0] == "evolve" {
		if err = lowerPriority(pid); err != nil {
			cancel()
		}
	}
	r := bufio.NewReaderSize(out, 65536)
	for err == nil {
		var line []byte
		line, err = r.ReadSlice('\n')
		if err == io.EOF && len(line) == 0 {
			err = nil
			break
		}
		if err != nil {
			err = errProtocol
			break
		}
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			err = errProtocol
			break
		}
		err = handle(line, in)
	}
	if err != nil {
		cancel()
	}
	in.Close()
	waitErr := cmd.Wait()
	close(finished)
	c.mu.Lock()
	delete(c.pids, pid)
	c.mu.Unlock()
	if parent.Err() != nil {
		return parent.Err()
	}
	if err != nil {
		return err
	}
	return waitErr
}
