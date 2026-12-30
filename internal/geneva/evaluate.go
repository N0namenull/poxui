package geneva

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/n0namenull/poxui/internal/model"
)

type evaluation struct {
	lane                int
	rejected            []string
	mu                  sync.Mutex
	group               sync.WaitGroup
	seen                map[int]bool
	busy                [2]bool
	workers, remaining  int
	winner              string
	verified, completed bool
	test                func(context.Context, int) bool
}

// Requests may complete out of order. Serialize stdin writes and reject
// duplicate ids or reuse of a worker's source-port block while still active.
func (e *evaluation) request(ctx context.Context, cancel context.CancelFunc, r event, in io.Writer) error {
	worker := -1
	base := model.GenevaFirstPort + model.GenevaPortsPerLane*e.lane
	for i := range e.workers {
		if r.Lports == fmt.Sprintf("%d-%d", base+64*i, base+64*i+63) {
			worker = i
			break
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if r.ID <= 0 || r.Run == nil || *r.Run != 0 || worker < 0 || worker >= e.workers || e.seen[r.ID] || e.busy[worker] || len(e.seen) >= 16 {
		return errProtocol
	}
	e.seen[r.ID] = true
	if !usable(r.Strategy) || e.winner != "" || e.remaining == 0 {
		_, err := fmt.Fprintf(in, "{\"id\":%d,\"ok\":false}\n", r.ID)
		return err
	}
	e.remaining--
	e.busy[worker] = true
	e.group.Add(1)
	go func() {
		defer e.group.Done()
		ok := e.test(ctx, base+64*worker)
		e.mu.Lock()
		defer e.mu.Unlock()
		e.busy[worker] = false
		// Once the first result is acknowledged, run closes stdin. A
		// concurrent worker must not turn that deliberate stop into EPIPE.
		if e.verified || ctx.Err() != nil {
			return
		}
		if !ok {
			e.rejected = append(e.rejected, r.Strategy)
		}
		if ok && e.winner == "" {
			e.winner = r.Strategy
		}
		if _, err := fmt.Fprintf(in, "{\"id\":%d,\"ok\":%t}\n", r.ID, ok); err != nil {
			cancel()
		}
	}()
	return nil
}
func (e *evaluation) run(ctx context.Context, c *runtimeCLI, k Key, args []string) (string, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	e.seen = make(map[int]bool)
	e.completed = false
	args = append(args, "--probe", "external", "--events", "-", "--ip", k.Addr.Addr().String(), "--port", strconv.Itoa(int(k.Addr.Port())), "--workers", strconv.Itoa(e.workers), "--local-ports", strconv.Itoa(model.GenevaFirstPort+model.GenevaPortsPerLane*e.lane), "--firewall", "none", "-q", strconv.Itoa(322+e.lane), "--mark", "0x20000000", "--runs", "1")
	err := c.run(ctx, args, func(line []byte, in io.Writer) error {
		if line[0] != '{' {
			num, _, ok := bytes.Cut(line, []byte{'\t'})
			if _, err := strconv.ParseFloat(string(num), 64); !ok || err != nil {
				return errProtocol
			}
			return nil
		}
		r, err := parseEvent(line)
		if err != nil {
			return err
		}
		switch r.Ev {
		case "start":
			if r.Proto != 1 {
				return errProtocol
			}
		case "eval_request":
			return e.request(ctx, cancel, r, in)
		case "eval":
			if r.Strategy == "" || r.Outcome == "" {
				return errProtocol
			}
			e.mu.Lock()
			if r.Outcome == "ok" && r.Strategy != "" && r.Strategy == e.winner {
				e.verified = true
			}
			e.completed = true
			stop := e.verified || e.winner == "" && e.remaining == 0 && !e.busy[0] && !e.busy[1]
			e.mu.Unlock()
			if stop {
				return errStop
			}
		case "exit":
			if r.Code == nil || *r.Code != 0 {
				return errProtocol
			}
		}
		return nil
	})
	if err != nil {
		cancel()
	}
	e.group.Wait()
	if errors.Is(err, errStop) && e.verified {
		return e.winner, nil
	}
	if errors.Is(err, errStop) {
		return "", nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 && args[0] == "eval" && e.completed && e.winner == "" {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !e.completed || e.winner != "" && !e.verified {
		return "", errProtocol
	}
	return e.winner, nil
}

var errStop = errors.New("evaluation complete")

func evolveArgs() []string {
	return strings.Fields("evolve --no-baseline --no-canary --population 4 --generations 2 --elite-clones 1 --allowed-retries 2 --in-trees 0 --out-trees 1 --no-gas --top 1")
}

func (c *runtimeCLI) search(ctx context.Context, k Key, workers int, limited bool, lane int, tried []string, history *strategyHistory, valid func(Key) bool) (string, bool, error) {
	budget := 15
	if limited {
		budget = 3
		workers = 1
	}
	e := evaluation{lane: lane, workers: workers, remaining: budget - len(tried), test: func(ctx context.Context, base int) bool {
		return probe(ctx, k, valid, nil, probeMark+lane*0x1000000, base) == success
	}}
	// Run history as a separate phase: a library candidate must never
	// preempt a known solution merely by completing on the other worker.
	var saved []string
	for _, s := range history.candidates(k.Addr.Port()) {
		if !slices.Contains(tried, s) {
			saved = append(saved, s)
		}
		if len(saved) >= min(4, e.remaining) {
			break
		}
	}
	if len(saved) > 0 {
		winner, err := e.run(ctx, c, k, append([]string{"eval"}, saved...))
		if ctx.Err() == nil && valid(k) {
			for _, s := range e.rejected {
				history.record(k, s, false)
			}
		}
		if err != nil {
			return "", false, err
		}
		if winner != "" {
			checked, err := c.check(ctx, winner)
			return checked, true, err
		}
		tried = append(tried, saved...)
	}
	if e.remaining == 0 {
		return "", false, errors.New("no working strategy")
	}
	var library []struct {
		Strategy string
		Ext      bool
		Server   bool `json:"server_side"`
	}
	if err := c.query(ctx, &library, "library", "--json", "--client-side", "--test", "tls"); err != nil {
		return "", false, err
	}
	var candidates []string
	for _, v := range library {
		if len(candidates) >= min(4, e.remaining) {
			break
		}
		if !v.Ext && !v.Server && usable(v.Strategy) && !slices.Contains(tried, v.Strategy) && !slices.Contains(candidates, v.Strategy) {
			candidates = append(candidates, v.Strategy)
		}
	}
	var winner string
	var err error
	if len(candidates) > 0 {
		winner, err = e.run(ctx, c, k, append([]string{"eval"}, candidates...))
	}
	if err == nil && winner == "" && !limited && e.remaining > 0 && valid(k) {
		winner, err = e.run(ctx, c, k, evolveArgs())
	}
	if err != nil {
		return "", false, err
	}
	if winner == "" {
		return "", false, errors.New("no working strategy")
	}
	checked, err := c.check(ctx, winner)
	return checked, false, err
}
