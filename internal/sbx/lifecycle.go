package sbx

import (
	"context"
	"fmt"
)

// StartDetached starts (or restarts) a sandbox without opening an interactive
// session: `sbx run --name NAME --detach`. The GUI uses this so the start
// itself is tracked in-process; attachment happens separately in a terminal
// window. Fails when no sandbox with that name exists.
func (r *Runner) StartDetached(ctx context.Context, name string) error {
	if _, err := r.run(ctx, "run", "--name", name, "--detach"); err != nil {
		return fmt.Errorf("start sandbox %q: %w", name, err)
	}
	return nil
}

// Stop stops a running sandbox without removing it; state is retained and the
// sandbox can be restarted with StartDetached.
func (r *Runner) Stop(ctx context.Context, name string) error {
	if _, err := r.run(ctx, "stop", name); err != nil {
		return fmt.Errorf("stop sandbox %q: %w", name, err)
	}
	return nil
}

// Remove permanently deletes a sandbox. force skips the CLI's own confirmation
// prompt; callers must obtain explicit user confirmation before passing true.
// Never use --all: blast radius is every sandbox on the machine.
func (r *Runner) Remove(ctx context.Context, name string, force bool) error {
	args := []string{"rm", name}
	if force {
		args = append(args, "--force")
	}
	if _, err := r.run(ctx, args...); err != nil {
		return fmt.Errorf("remove sandbox %q: %w", name, err)
	}
	return nil
}
