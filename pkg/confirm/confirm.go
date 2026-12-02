// Package confirm implements the single confirmation rule for destructive
// commands (deleting resources, purging all cache, powering off, rebooting
// or rebuilding servers, detaching volumes, revoking keys, ...):
//
//   - --yes/-y (or the --force/-f alias) skips the prompt.
//   - Without --yes, stdin must be a terminal: the user is asked to type the
//     resource identifier or "yes".
//   - Without --yes and without a terminal (scripts, CI, AI agents) the
//     command refuses to run instead of reading stdin.
package confirm

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/mattn/go-isatty"
	"github.com/spf13/cobra"
)

const (
	// FlagYes skips the confirmation prompt.
	FlagYes = "yes"
	// FlagForce is an alias of FlagYes kept for compatibility.
	FlagForce = "force"
	// Annotation marks a command as destructive in cobra.Command.Annotations,
	// so other tooling can discover these commands.
	Annotation = "mizbancloud.com/destructive"
)

// isTerminal reports whether r is an interactive terminal. Tests replace it.
var isTerminal = func(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok {
		return false
	}
	fd := f.Fd()
	return isatty.IsTerminal(fd) || isatty.IsCygwinTerminal(fd)
}

// Error is returned when a destructive action was not confirmed.
type Error struct {
	// Action describes what would have happened, e.g. "delete server 42".
	Action string
	// NonInteractive is true when the command refused because stdin is not a
	// terminal and --yes was not given; false when the user declined.
	NonInteractive bool
}

func (e *Error) Error() string {
	if e.NonInteractive {
		return fmt.Sprintf("destructive action: re-run with --yes after the user confirmed (%s; stdin is not a terminal)", e.Action)
	}
	return fmt.Sprintf("aborted: %s was not confirmed", e.Action)
}

// AddFlags marks cmd as destructive and registers --yes/-y and --force/-f.
func AddFlags(cmd *cobra.Command) {
	cmd.Flags().BoolP(FlagYes, "y", false, "Skip the confirmation prompt (required when stdin is not a terminal)")
	cmd.Flags().BoolP(FlagForce, "f", false, "Alias for --yes")
	_ = cmd.Flags().MarkHidden(FlagForce)
	if cmd.Annotations == nil {
		cmd.Annotations = map[string]string{}
	}
	cmd.Annotations[Annotation] = "true"
}

// IsDestructive reports whether cmd was registered with AddFlags.
func IsDestructive(cmd *cobra.Command) bool {
	return cmd.Annotations[Annotation] == "true"
}

// Destructive asks for confirmation before action (e.g. "delete server 42").
// target is the resource identifier the user may type instead of "yes".
// It returns nil when the action may proceed and an *Error otherwise.
func Destructive(cmd *cobra.Command, action, target string) error {
	yes, err := cmd.Flags().GetBool(FlagYes)
	if err != nil {
		return fmt.Errorf("internal error: %s does not define --%s", cmd.CommandPath(), FlagYes)
	}
	force, _ := cmd.Flags().GetBool(FlagForce)
	if yes || force {
		return nil
	}

	in := cmd.InOrStdin()
	if !isTerminal(in) {
		return &Error{Action: action, NonInteractive: true}
	}

	w := cmd.ErrOrStderr()
	fmt.Fprintf(w, "You are about to %s.\n", action)
	if target != "" && !strings.EqualFold(target, "yes") {
		fmt.Fprintf(w, "Type %q or \"yes\" to confirm: ", target)
	} else {
		fmt.Fprint(w, "Type \"yes\" to confirm: ")
	}

	line, _ := bufio.NewReader(in).ReadString('\n')
	answer := strings.TrimSpace(line)
	if strings.EqualFold(answer, "yes") || (target != "" && answer == target) {
		return nil
	}
	return &Error{Action: action}
}
