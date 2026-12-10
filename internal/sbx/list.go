package sbx

import (
	"context"
	"encoding/json"
	"fmt"
)

// Sandbox is one entry from `sbx ls --format json`. Field names verified
// against sbx v0.55.0 output (docs/samples/ls.json); workspace and published
// ports only appear when the sandbox has them.
type Sandbox struct {
	Name       string `json:"name"`
	ID         string `json:"id"`
	Agent      string `json:"agent"`
	Status     string `json:"status"`
	Workspace  string `json:"workspace,omitempty"`
	CreatedAt  string `json:"created_at"`
	LastUsedAt string `json:"last_used_at"`
}

// List returns all local sandboxes.
func (r *Runner) List(ctx context.Context) ([]Sandbox, error) {
	out, err := r.run(ctx, "ls", "--format", "json")
	if err != nil {
		return nil, err
	}
	var sandboxes []Sandbox
	if err := json.Unmarshal([]byte(out), &sandboxes); err != nil {
		return nil, fmt.Errorf("parse 'sbx ls' output: %w (raw: %.200s)", err, out)
	}
	return sandboxes, nil
}
