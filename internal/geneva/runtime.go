package geneva

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

type event struct {
	Ev, Mode, Backend, Firewall, Strategy, Lports, Outcome string
	Proto, Queue, ID                                       int
	Run                                                    *int
	Code                                                   *int
	Packets                                                *uint64 `json:"pkts_out"`
}

func parseEvent(line []byte) (event, error) {
	var e event
	if json.Unmarshal(line, &e) != nil || e.Ev == "" || e.Ev == "error" || len(e.Strategy) > 2048 {
		return e, errProtocol
	}
	return e, nil
}
func usable(s string) bool {
	return len(s) > 0 && len(s) <= 2048 && strings.HasPrefix(s, "[") && strings.HasSuffix(strings.TrimSpace(s), `\/`) && !strings.Contains(s, "sleep") && !strings.ContainsAny(s, "\r\n\x00")
}
func (c *runtimeCLI) check(ctx context.Context, s string) (string, error) {
	var v struct {
		OK       bool
		Strategy string
		In, Out  []json.RawMessage
	}
	if !usable(s) {
		return "", errProtocol
	}
	if err := c.query(ctx, &v, "check", "--json", s); err != nil {
		return "", err
	}
	if !v.OK || !usable(v.Strategy) || len(v.In) != 0 || len(v.Out) == 0 {
		return "", errProtocol
	}
	return v.Strategy, nil
}

// runSlot outlives the search that created it; the policy context owns it.
func (c *runtimeCLI) runSlot(lifetime, search context.Context, index int, strategy string) (*slot, error) {
	ctx, cancel := context.WithCancel(lifetime)
	done := make(chan struct{})
	ready := make(chan struct{})
	s := &slot{ctx: ctx, cancel: cancel, done: done, strategy: strategy, last: time.Now(), flows: make(map[*markedConn]struct{})}
	queue := 320 + index
	args := []string{"run", "--firewall", "none", "-4", "--dir", "out", "--proto", "tcp", "-p", "80,443", "-q", strconv.Itoa(queue), "--mark", "0x20000000", "--queue-maxlen", "128", "--events", "-", "--stats-interval", "5", "-s", strategy}
	go func() {
		defer close(done)
		defer cancel()
		started, serving := false, false
		watch := time.AfterFunc(15*time.Second, cancel)
		defer watch.Stop()
		_ = c.run(ctx, args, func(line []byte, _ io.Writer) error {
			e, err := parseEvent(line)
			if err != nil {
				return err
			}
			switch e.Ev {
			case "start":
				if started || e.Mode != "run" || e.Proto != 1 || e.Queue != queue || e.Backend != "nfqueue" {
					return errProtocol
				}
				started = true
			case "ready":
				if !started || serving || e.Firewall != "none" || e.Backend != "nfqueue" {
					return errProtocol
				}
				serving = true
				close(ready)
			case "stats":
				if e.Packets == nil {
					return errProtocol
				}
				watch.Reset(15 * time.Second)
			case "exit":
				return errors.New("Geneva slot exited")
			}
			return nil
		})
	}()
	select {
	case <-ready:
		return s, nil
	case <-search.Done():
	case <-done:
	case <-time.After(3 * time.Second):
	}
	cancel()
	<-done
	return nil, fmt.Errorf("Geneva queue %d not ready", queue)
}
