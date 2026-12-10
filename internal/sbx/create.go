package sbx

import (
	"context"
	"fmt"
	"time"
)

// CreateTimeout caps a create invocation. Image pulls and kit assembly can
// take minutes, far beyond DefaultTimeout.
const CreateTimeout = 5 * time.Minute

// CreateRequest describes a sandbox to create.
type CreateRequest struct {
	Name      string // required; must satisfy sbx naming rules
	Agent     string // built-in agent name (e.g. "shell") or kit reference
	Workspace string // host path to bind-mount; empty = no workspace mount
}

// Create creates a sandbox without attaching an agent session:
// `sbx create AGENT [PATH] --name NAME`. On success the sandbox exists but is
// not attached; use AttachCommand plus a terminal launcher for that.
func (r *Runner) Create(ctx context.Context, req CreateRequest) error {
	args := []string{"create"}
	if req.Agent != "" {
		args = append(args, req.Agent)
	}
	if req.Workspace != "" {
		args = append(args, req.Workspace)
	}
	if req.Name != "" {
		args = append(args, "--name", req.Name)
	}
	args = append(args, "--no-progress")

	if _, err := r.runWithTimeout(ctx, CreateTimeout, args...); err != nil {
		return fmt.Errorf("create sandbox %q: %w", req.Name, err)
	}
	return nil
}

// AttachCommand returns the shell command that attaches an interactive agent
// session to an existing sandbox (restarting it first when stopped). The name
// must be validated by the caller; sbx names are restricted to [A-Za-z0-9.-].
func AttachCommand(name string) string {
	return "sbx run --name " + name
}
