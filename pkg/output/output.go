// Package output implements the global --output flag and the helpers every
// command uses to print results.
//
// Rules:
//   - table (default): human-readable text on stdout.
//   - json: exactly one JSON document on stdout and nothing else. Read
//     commands print the API data as returned; commands that change something
//     print {"success": true, "message": "...", "data": ...}.
//   - Prompts, warnings and errors always go to stderr.
package output

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

// FlagName is the name of the global output flag.
const FlagName = "output"

// Format is an output format.
type Format string

const (
	FormatTable Format = "table"
	FormatJSON  Format = "json"
)

// ParseFormat validates an --output value.
func ParseFormat(s string) (Format, error) {
	switch Format(strings.ToLower(strings.TrimSpace(s))) {
	case FormatTable, "":
		return FormatTable, nil
	case FormatJSON:
		return FormatJSON, nil
	}
	return "", fmt.Errorf("invalid output format %q (valid: table, json)", s)
}

type formatValue struct{ f *Format }

func (v *formatValue) String() string { return string(*v.f) }
func (v *formatValue) Type() string   { return "format" }
func (v *formatValue) Set(s string) error {
	f, err := ParseFormat(s)
	if err != nil {
		return err
	}
	*v.f = f
	return nil
}

// jsonValue backs the legacy --json switch; it shares state with --output.
type jsonValue struct{ f *Format }

func (v *jsonValue) String() string { return strconv.FormatBool(*v.f == FormatJSON) }
func (v *jsonValue) Type() string   { return "bool" }
func (v *jsonValue) Set(s string) error {
	on, err := strconv.ParseBool(s)
	if err != nil {
		return err
	}
	if on {
		*v.f = FormatJSON
	} else if *v.f == FormatJSON {
		*v.f = FormatTable
	}
	return nil
}

// AddFlags registers --output/-o (and the hidden legacy --json switch) as
// persistent flags of cmd, normally the root command.
func AddFlags(cmd *cobra.Command) {
	f := FormatTable
	cmd.PersistentFlags().VarP(&formatValue{&f}, FlagName, "o", "Output format: table or json")
	cmd.PersistentFlags().Var(&jsonValue{&f}, "json", "Same as --output json")
	cmd.PersistentFlags().Lookup("json").NoOptDefVal = "true"
	_ = cmd.PersistentFlags().MarkHidden("json")
}

// FormatOf returns the output format selected for cmd.
func FormatOf(cmd *cobra.Command) Format {
	if cmd == nil {
		return FormatTable
	}
	if fl := cmd.Flag(FlagName); fl != nil {
		if f, err := ParseFormat(fl.Value.String()); err == nil {
			return f
		}
	}
	return FormatTable
}

// IsJSON reports whether cmd runs in JSON output mode.
func IsJSON(cmd *cobra.Command) bool { return FormatOf(cmd) == FormatJSON }

// Print shows the result of a read command: data as JSON in json mode,
// otherwise whatever table renders.
func Print(cmd *cobra.Command, data any, table func() error) error {
	if IsJSON(cmd) || table == nil {
		return WriteJSON(cmd.OutOrStdout(), data)
	}
	return table()
}

// JSON writes data to cmd's stdout as indented JSON.
func JSON(cmd *cobra.Command, data any) error {
	return WriteJSON(cmd.OutOrStdout(), data)
}

// Result is the JSON shape printed by commands that change something.
type Result struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

// Done reports a completed action: msg on stdout in table mode, a Result
// with data in json mode.
func Done(cmd *cobra.Command, msg string, data any) error {
	return DoneWith(cmd, msg, data, nil)
}

// DoneWith is Done with custom table output.
func DoneWith(cmd *cobra.Command, msg string, data any, table func() error) error {
	if IsJSON(cmd) {
		return WriteJSON(cmd.OutOrStdout(), Result{Success: true, Message: msg, Data: dataOrNil(data)})
	}
	if table != nil {
		return table()
	}
	_, err := fmt.Fprintln(cmd.OutOrStdout(), msg)
	return err
}

// Warnf prints a warning to stderr.
func Warnf(cmd *cobra.Command, format string, args ...any) {
	fmt.Fprintf(cmd.ErrOrStderr(), "warning: "+format+"\n", args...)
}

// WriteJSON encodes v as indented JSON without HTML escaping. A nil slice is
// written as [] and an empty json.RawMessage as null.
func WriteJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(normalize(v))
}

func normalize(v any) any {
	switch x := v.(type) {
	case nil:
		return nil
	case json.RawMessage:
		if len(bytes.TrimSpace(x)) == 0 {
			return nil
		}
		return x
	}
	if rv := reflect.ValueOf(v); rv.Kind() == reflect.Slice && rv.IsNil() {
		return []struct{}{}
	}
	return v
}

func dataOrNil(v any) any {
	switch x := v.(type) {
	case nil:
		return nil
	case json.RawMessage:
		t := bytes.TrimSpace(x)
		if len(t) == 0 || string(t) == "null" {
			return nil
		}
		return x
	}
	return v
}
