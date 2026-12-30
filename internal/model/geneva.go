package model

import (
	"fmt"
	"gopkg.in/yaml.v3"
)

// Geneva reserves one source-port block per search lane, even when fewer lanes are active.
const (
	GenevaLanes        = 3
	GenevaPortsPerLane = 128
	GenevaFirstPort    = 30000
	GenevaLastPort     = GenevaFirstPort + GenevaPortsPerLane*GenevaLanes - 1
)

// Geneva is opt-in. A nil section keeps legacy connection identifiers intact.
type Geneva struct {
	Enabled         bool         `json:"enabled" yaml:"enabled"`
	Processes       *GenevaLimit `json:"processes,omitempty" yaml:"processes,omitempty"`
	Workers         *GenevaLimit `json:"workers,omitempty" yaml:"workers,omitempty"`
	TimeoutSeconds  *GenevaLimit `json:"timeout_seconds,omitempty" yaml:"timeout_seconds,omitempty"`
	CooldownMinutes *GenevaLimit `json:"cooldown_minutes,omitempty" yaml:"cooldown_minutes,omitempty"`
}

type GenevaLimit int

func (n *GenevaLimit) UnmarshalYAML(node *yaml.Node) error {
	if node.Tag != "!!int" {
		return fmt.Errorf("geneva: expected integer at line %d", node.Line)
	}
	return node.Decode((*int)(n))
}
func (n *GenevaLimit) Or(def int) int {
	if n == nil {
		return def
	}
	return int(*n)
}
func (g *Geneva) Active() bool { return g != nil && g.Enabled }
func (g *Geneva) validate(add func(string, ...any)) {
	if g == nil {
		return
	}
	for _, v := range []struct {
		name     string
		n        *GenevaLimit
		min, max GenevaLimit
	}{{"processes", g.Processes, 1, GenevaLanes}, {"workers", g.Workers, 1, 2}, {"timeout_seconds", g.TimeoutSeconds, 5, 60}, {"cooldown_minutes", g.CooldownMinutes, 5, 1440}} {
		if v.n != nil && (*v.n < v.min || *v.n > v.max) {
			add("geneva.%s: expected %d..%d", v.name, v.min, v.max)
		}
	}
}
func GenevaTarget(t string) bool {
	return t == TargetGeneva || t == TargetVPNOnly || t == TargetDirectOnly
}

// GenevaFallback never converts an unavailable tunnel to direct.
func (c *Config) GenevaFallback() string {
	for _, cn := range c.Connections {
		if !cn.Disabled {
			return cn.ID
		}
	}
	return TargetBlock
}
