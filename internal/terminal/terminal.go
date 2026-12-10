// Package terminal opens the system terminal so agent sessions attach outside
// the app. Design decision (plan.md M2a): the app orchestrates creation and
// tracks errors in-process; the interactive session lives in a real terminal
// window where TUIs behave natively.
//
// macOS only for now, via AppleScript/osascript. Windows/Linux launchers are
// out of current scope.
package terminal

import (
	"context"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// spawnTimeout caps the handoff to the terminal app; opening a window is fast
// and never waits for the command itself to finish.
const spawnTimeout = 15 * time.Second

// OpenInTerminal opens a new Terminal.app window running command and activates
// Terminal. It returns once the window has been handed off, not when command
// finishes. Callers should restrict interpolated values to safe character sets
// (sandbox names are [A-Za-z0-9.-]); command is additionally escaped for the
// AppleScript string literal.
func OpenInTerminal(ctx context.Context, command string) error {
	if runtime.GOOS != "darwin" {
		return fmt.Errorf("opening terminals is only supported on macOS (got %s)", runtime.GOOS)
	}
	script := "tell application \"Terminal\"\nactivate\ndo script " + appleQuote(command) + "\nend tell"

	ctx, cancel := context.WithTimeout(ctx, spawnTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "osascript", "-e", script).CombinedOutput()
	if err != nil {
		return fmt.Errorf("open terminal: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// appleQuote escapes s for embedding in an AppleScript double-quoted string.
func appleQuote(s string) string {
	replacer := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	return `"` + replacer.Replace(s) + `"`
}
