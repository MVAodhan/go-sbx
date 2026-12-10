package sbx

import (
	"context"
	"encoding/json"
	"fmt"
)

// Inspect is the decoded form of `sbx inspect NAME --format json`, verified
// against sbx v0.55.0 (docs/samples/inspect.json). Mount lists and MCP server
// entries keep their raw JSON because element shapes vary by configuration;
// the UI currently reports counts only.
type Inspect struct {
	ID                  string          `json:"id"`
	CreatedAt           string          `json:"created_at"`
	Name                string          `json:"name"`
	Agent               string          `json:"agent"`
	Kits                []string        `json:"kits"`
	State               string          `json:"state"`
	CreatedVersion      string          `json:"created_version"`
	Uptime              string          `json:"uptime"`
	Image               string          `json:"image"`
	ImageDigest         string          `json:"image_digest"`
	Network             string          `json:"network"`
	NetworkPolicy       NetworkPolicy   `json:"network_policy"`
	Proxy               string          `json:"proxy"`
	Secrets             []Secret        `json:"secrets"`
	MCPGateway          bool            `json:"mcp_gateway"`
	MCPMode             string          `json:"mcp_mode"`
	MCPServers          json.RawMessage `json:"mcp_servers"`
	RuntimeMounts       json.RawMessage `json:"runtime_mounts"`
	Sessions            int             `json:"sessions"`
	DaemonVersion       string          `json:"daemon_version"`
	DaemonUptime        string          `json:"daemon_uptime"`
	HostMounts          json.RawMessage `json:"host_mounts"`
	WorkingDir          string          `json:"working_dir"`
	EffectiveWorkingDir string          `json:"effective_working_dir"`
}

// NetworkPolicy describes the egress policy scope reported by inspect.
type NetworkPolicy struct {
	Scope string `json:"scope"`
}

// Secret is a credential reference visible to the sandbox (names only; values
// are never exposed through sbx).
type Secret struct {
	Name   string `json:"name"`
	Source string `json:"source"`
}

// Inspect returns details for one sandbox by name.
func (r *Runner) Inspect(ctx context.Context, name string) (*Inspect, error) {
	out, err := r.run(ctx, "inspect", name, "--format", "json")
	if err != nil {
		return nil, err
	}
	var insp Inspect
	if err := json.Unmarshal([]byte(out), &insp); err != nil {
		return nil, fmt.Errorf("parse 'sbx inspect' output: %w (raw: %.200s)", err, out)
	}
	return &insp, nil
}
