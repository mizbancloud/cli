package confirm

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// setTerminal makes isTerminal return tty for the duration of the test.
func setTerminal(t *testing.T, tty bool) {
	t.Helper()
	old := isTerminal
	isTerminal = func(io.Reader) bool { return tty }
	t.Cleanup(func() { isTerminal = old })
}

// runDestructive runs a destructive command with args and stdin; it reports
// whether the action ran.
func runDestructive(t *testing.T, stdin string, args ...string) (ran bool, stderr string, err error) {
	t.Helper()
	cmd := &cobra.Command{
		Use:           "delete [id]",
		Args:          cobra.ExactArgs(1),
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := Destructive(cmd, "delete server "+args[0], args[0]); err != nil {
				return err
			}
			ran = true
			return nil
		},
	}
	AddFlags(cmd)
	var errOut bytes.Buffer
	cmd.SetIn(strings.NewReader(stdin))
	cmd.SetOut(io.Discard)
	cmd.SetErr(&errOut)
	cmd.SetArgs(args)
	err = cmd.Execute()
	return ran, errOut.String(), err
}

func TestNonInteractiveRefusesWithoutYes(t *testing.T) {
	setTerminal(t, false)
	// Even "yes" on a piped stdin must not be read as consent.
	ran, stderr, err := runDestructive(t, "yes\n", "42")
	if ran {
		t.Fatal("destructive action ran without --yes")
	}
	var ce *Error
	if !errors.As(err, &ce) || !ce.NonInteractive {
		t.Fatalf("expected non-interactive *Error, got %v", err)
	}
	if !strings.Contains(err.Error(), "destructive action: re-run with --yes after the user confirmed") {
		t.Fatalf("unexpected message: %v", err)
	}
	if !strings.Contains(err.Error(), "delete server 42") {
		t.Fatalf("message should name the action: %v", err)
	}
	if stderr != "" {
		t.Fatalf("no prompt expected in non-interactive mode, got %q", stderr)
	}
}

func TestYesAndForceSkipPrompt(t *testing.T) {
	setTerminal(t, false)
	for _, flag := range []string{"--yes", "-y", "--force", "-f"} {
		ran, stderr, err := runDestructive(t, "", "42", flag)
		if err != nil || !ran {
			t.Fatalf("%s: ran=%v err=%v", flag, ran, err)
		}
		if stderr != "" {
			t.Fatalf("%s: unexpected prompt %q", flag, stderr)
		}
	}
}

func TestExplicitYesFalseStillRequiresConfirmation(t *testing.T) {
	setTerminal(t, false)
	ran, _, err := runDestructive(t, "", "42", "--yes=false")
	if ran || err == nil {
		t.Fatalf("--yes=false must not skip confirmation (ran=%v err=%v)", ran, err)
	}
}

func TestInteractiveAccepts(t *testing.T) {
	setTerminal(t, true)
	for _, answer := range []string{"yes\n", "YES\r\n", "42\n", "  42  \n"} {
		ran, stderr, err := runDestructive(t, answer, "42")
		if err != nil || !ran {
			t.Fatalf("answer %q: ran=%v err=%v", answer, ran, err)
		}
		if !strings.Contains(stderr, "You are about to delete server 42") || !strings.Contains(stderr, `"42"`) {
			t.Fatalf("answer %q: unexpected prompt %q", answer, stderr)
		}
	}
}

func TestInteractiveDeclines(t *testing.T) {
	setTerminal(t, true)
	for _, answer := range []string{"no\n", "y\n", "\n", "", "43\n"} {
		ran, _, err := runDestructive(t, answer, "42")
		if ran {
			t.Fatalf("answer %q: action ran", answer)
		}
		var ce *Error
		if !errors.As(err, &ce) || ce.NonInteractive {
			t.Fatalf("answer %q: expected an aborted *Error, got %v", answer, err)
		}
	}
}

func TestAddFlagsMarksCommand(t *testing.T) {
	cmd := &cobra.Command{Use: "x"}
	if IsDestructive(cmd) {
		t.Fatal("not destructive before AddFlags")
	}
	AddFlags(cmd)
	if !IsDestructive(cmd) {
		t.Fatal("destructive after AddFlags")
	}
	if f := cmd.Flags().Lookup(FlagForce); f == nil || !f.Hidden {
		t.Fatal("--force should exist and be hidden")
	}
	if f := cmd.Flags().ShorthandLookup("y"); f == nil || f.Name != FlagYes {
		t.Fatal("-y should be the shorthand of --yes")
	}
}

func TestMissingFlagIsAnInternalError(t *testing.T) {
	cmd := &cobra.Command{Use: "x"}
	if err := Destructive(cmd, "do it", ""); err == nil {
		t.Fatal("expected an error when --yes is not registered")
	}
}
