package cli

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"

	"github.com/spf13/cobra"

	"github.com/mizbancloud/cli/pkg/api"
	"github.com/mizbancloud/cli/pkg/confirm"
	"github.com/mizbancloud/cli/pkg/output"
)

// Exit codes. They are part of the CLI contract (see README).
const (
	ExitOK           = 0 // success
	ExitError        = 1 // API, network or other runtime error
	ExitUsage        = 2 // invalid command, flag or argument
	ExitAuth         = 3 // missing/invalid token (401) or not permitted (403)
	ExitNotFound     = 4 // resource not found (404)
	ExitNotConfirmed = 5 // destructive action not confirmed
	ExitRateLimited  = 6 // too many requests (429)
)

// UsageError marks invalid command-line usage.
type UsageError struct{ Err error }

func (e *UsageError) Error() string { return e.Err.Error() }
func (e *UsageError) Unwrap() error { return e.Err }

// Execute runs the CLI with the process arguments and returns the exit code.
func Execute() int {
	return Run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
}

// Run executes the CLI with args and returns the exit code. Errors are
// printed to stderr (as JSON when --output json is selected).
func Run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	root := NewRootCmd()
	started := false
	prepare(root, &started)

	root.SetArgs(args)
	root.SetIn(stdin)
	root.SetOut(stdout)
	root.SetErr(stderr)

	cmd, err := root.ExecuteC()
	if err == nil {
		return ExitOK
	}
	// Anything that fails before a command's RunE starts is a usage error:
	// unknown command or flag, wrong arguments, missing required flags.
	if !started && ExitCode(err) == ExitError {
		err = &UsageError{Err: err}
	}
	code := ExitCode(err)
	reportError(root, cmd, err, code, stderr)
	return code
}

// prepare wraps every runnable command to record that execution started and
// makes command groups reject unknown subcommands instead of printing help
// with exit code 0.
func prepare(c *cobra.Command, started *bool) {
	for _, sub := range c.Commands() {
		prepare(sub, started)
	}
	switch {
	case c.RunE != nil:
		orig := c.RunE
		c.RunE = func(cmd *cobra.Command, args []string) error {
			*started = true
			return orig(cmd, args)
		}
	case c.Run != nil:
		orig := c.Run
		c.Run = func(cmd *cobra.Command, args []string) {
			*started = true
			orig(cmd, args)
		}
	case c.HasSubCommands():
		c.Args = cobra.ArbitraryArgs
		c.RunE = func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 {
				return &UsageError{Err: fmt.Errorf("unknown command %q for %q", args[0], cmd.CommandPath())}
			}
			return cmd.Help()
		}
	}
}

// ExitCode maps an error to the process exit code.
func ExitCode(err error) int {
	if err == nil {
		return ExitOK
	}
	var usageErr *UsageError
	if errors.As(err, &usageErr) {
		return ExitUsage
	}
	var confirmErr *confirm.Error
	if errors.As(err, &confirmErr) {
		return ExitNotConfirmed
	}
	if errors.Is(err, api.ErrNoToken) {
		return ExitAuth
	}
	var apiErr *api.Error
	if errors.As(err, &apiErr) {
		switch apiErr.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			return ExitAuth
		case http.StatusNotFound:
			return ExitNotFound
		case http.StatusTooManyRequests:
			return ExitRateLimited
		}
	}
	return ExitError
}

type errorBody struct {
	Message    string              `json:"message"`
	ExitCode   int                 `json:"exit_code"`
	Status     int                 `json:"status,omitempty"`
	APIMessage string              `json:"api_message,omitempty"`
	Errors     map[string][]string `json:"errors,omitempty"`
}

func reportError(root, cmd *cobra.Command, err error, code int, stderr io.Writer) {
	if output.IsJSON(root) {
		body := errorBody{Message: err.Error(), ExitCode: code}
		var apiErr *api.Error
		if errors.As(err, &apiErr) {
			body.Status = apiErr.StatusCode
			body.APIMessage = apiErr.Message
			body.Errors = apiErr.Fields
		}
		_ = output.WriteJSON(stderr, map[string]errorBody{"error": body})
		return
	}
	fmt.Fprintf(stderr, "Error: %v\n", err)
	if code == ExitUsage && cmd != nil {
		fmt.Fprintf(stderr, "Run '%s --help' for usage.\n", cmd.CommandPath())
	}
}
