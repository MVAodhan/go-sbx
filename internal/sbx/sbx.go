// Package sbx is a thin adapter over the Docker Sandboxes `sbx` CLI.
//
// Every invocation passes --no-input so the GUI can never hang on an interactive
// prompt, and prefers --format json where the verb supports it. The adapter owns
// timeouts, exit-code mapping, and error classification (daemon-down,
// not-logged-in, timeout, cli-error).
//
// List/Inspect typed parsing lands after recon captures real JSON output
// (plan.md M1); see docs/samples/.
package sbx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// DefaultTimeout caps a single sbx invocation. Queries against a healthy daemon
// return in well under a second; this only guards against hangs.
const DefaultTimeout = 20 * time.Second

// Runner executes the sbx CLI. The zero value is ready to use with defaults.
type Runner struct {
	// Bin is the executable name or path. Defaults to "sbx" (resolved via PATH).
	Bin string
	// Timeout overrides DefaultTimeout per invocation. Zero means default.
	Timeout time.Duration
}

func (r *Runner) bin() string {
	if r.Bin == "" {
		return "sbx"
	}
	return r.Bin
}

func (r *Runner) timeout() time.Duration {
	if r.Timeout <= 0 {
		return DefaultTimeout
	}
	return r.Timeout
}

// Kind classifies why an sbx invocation failed, so the UI can offer the right
// remediation instead of a generic error toast.
type Kind int

const (
	// KindCLI means sbx ran and reported failure (bad arguments, missing sandbox…).
	KindCLI Kind = iota
	// KindTimeout means the invocation exceeded the runner timeout.
	KindTimeout
	// KindDaemonDown means Docker Desktop / sandboxd is unreachable.
	KindDaemonDown
	// KindNotLoggedIn means the sbx session is missing or invalid.
	KindNotLoggedIn
	// KindNotFound means the sbx binary itself could not be executed.
	KindNotFound
)

func (k Kind) String() string {
	switch k {
	case KindTimeout:
		return "timeout"
	case KindDaemonDown:
		return "daemon-down"
	case KindNotLoggedIn:
		return "not-logged-in"
	case KindNotFound:
		return "not-found"
	default:
		return "cli-error"
	}
}

// Error wraps a failed sbx invocation with its classified kind and raw stderr.
type Error struct {
	Kind   Kind
	Err    error
	Stderr string
}

func (e *Error) Error() string {
	if msg := firstLine(e.Stderr); msg != "" {
		return fmt.Sprintf("sbx (%s): %s", e.Kind, msg)
	}
	return fmt.Sprintf("sbx (%s): %v", e.Kind, e.Err)
}

func (e *Error) Unwrap() error { return e.Err }

// classify maps stderr text (and the timeout signal) onto a Kind. Signatures
// come from observed failures; extend as new ones appear during manual testing.
func classify(stderr string, timedOut, notFound bool) Kind {
	switch {
	case notFound:
		return KindNotFound
	case timedOut:
		return KindTimeout
	}
	lower := strings.ToLower(stderr)
	switch {
	case strings.Contains(lower, "failed to connect to the docker"),
		strings.Contains(lower, "cannot connect to the docker daemon"),
		strings.Contains(lower, "is the docker daemon running"):
		return KindDaemonDown
	case strings.Contains(lower, "login"),
		strings.Contains(lower, "unauthorized"),
		strings.Contains(lower, "authentication"),
		strings.Contains(lower, "credential"):
		return KindNotLoggedIn
	default:
		return KindCLI
	}
}

// run executes sbx with the given arguments (without --no-input, which is
// always appended) and returns stdout. Failures are returned as *Error.
func (r *Runner) run(ctx context.Context, args ...string) (string, error) {
	return r.runWithTimeout(ctx, r.timeout(), args...)
}

// runWithTimeout executes sbx with an explicit per-call timeout cap, for verbs
// whose normal duration differs from the default (e.g. create).
func (r *Runner) runWithTimeout(ctx context.Context, timeout time.Duration, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, r.bin(), append(args, "--no-input")...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	runErr := cmd.Run()
	if runErr == nil {
		return stdout.String(), nil
	}

	timedOut := ctx.Err() == context.DeadlineExceeded
	notFound := errors.Is(runErr, exec.ErrNotFound)
	return "", &Error{
		Kind:   classify(stderr.String(), timedOut, notFound),
		Err:    runErr,
		Stderr: stderr.String(),
	}
}

// Health reports whether the prerequisites for using the app are met. It never
// fails hard: callers render Health.Problem as guidance when it is non-empty.
type Health struct {
	SbxVersion string `json:"sbx_version"` // e.g. "v0.55.0"; empty when the CLI is missing
	RuntimeUp  bool   `json:"runtime_up"`  // local sandbox runtime (sandboxd) reachable
	LoggedIn   bool   `json:"logged_in"`
	Problem    string `json:"problem"` // empty when healthy; otherwise a remediation hint
}

// Health probes the local environment: sbx presence, Docker daemon reachability,
// and login state (via a real `sbx ls` round trip).
func (r *Runner) Health(ctx context.Context) Health {
	var h Health

	out, err := r.run(ctx, "version")
	if err != nil {
		var e *Error
		if errors.As(err, &e) && e.Kind == KindNotFound {
			h.Problem = "The sbx CLI was not found. Install it per https://docs.docker.com/ai/sandboxes/install/ (e.g. 'brew install docker/tap/sbx'), then verify with 'sbx version'."
			return h
		}
		// Version check failed for another reason; keep probing anyway.
	} else {
		h.SbxVersion = extractVersion(out)
	}

	if _, err := r.run(ctx, "ls", "--format", "json"); err != nil {
		var e *Error
		if errors.As(err, &e) {
			switch e.Kind {
			case KindDaemonDown:
				h.Problem = "The local sandbox runtime does not appear to be reachable. Check 'sbx daemon' status and your system requirements at https://docs.docker.com/ai/sandboxes/install/."
			case KindNotLoggedIn:
				h.Problem = "Not signed in to Docker. Run 'sbx login' in a terminal, then try again."
			default:
				h.Problem = "'sbx ls' failed: " + firstLine(e.Stderr)
			}
		}
		return h
	}

	h.RuntimeUp = true
	h.LoggedIn = true
	return h
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return strings.TrimSpace(s[:i])
	}
	return strings.TrimSpace(s)
}

// versionRe pulls the semantic version out of `sbx version` output, which is
// otherwise a verbose line like "sbx version v0.55.2 <commit> (build …)".
var versionRe = regexp.MustCompile(`v\d+\.\d+\.\d+`)

func extractVersion(out string) string {
	if m := versionRe.FindString(out); m != "" {
		return m
	}
	return firstLine(strings.TrimSpace(out))
}
