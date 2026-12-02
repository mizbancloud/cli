package output

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// newCmd returns a root with the output flags and a child command that runs fn.
func newCmd(fn func(cmd *cobra.Command) error) (*cobra.Command, *bytes.Buffer, *bytes.Buffer) {
	root := &cobra.Command{Use: "root", SilenceUsage: true, SilenceErrors: true}
	AddFlags(root)
	child := &cobra.Command{Use: "child", RunE: func(cmd *cobra.Command, args []string) error { return fn(cmd) }}
	root.AddCommand(child)
	var out, errOut bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errOut)
	return root, &out, &errOut
}

func run(t *testing.T, fn func(cmd *cobra.Command) error, args ...string) (string, string) {
	t.Helper()
	root, out, errOut := newCmd(fn)
	root.SetArgs(append([]string{"child"}, args...))
	if err := root.Execute(); err != nil {
		t.Fatalf("execute %v: %v", args, err)
	}
	return out.String(), errOut.String()
}

func TestParseFormat(t *testing.T) {
	for in, want := range map[string]Format{"": FormatTable, "table": FormatTable, "JSON": FormatJSON, " json ": FormatJSON} {
		got, err := ParseFormat(in)
		if err != nil || got != want {
			t.Errorf("ParseFormat(%q) = %q, %v", in, got, err)
		}
	}
	if _, err := ParseFormat("yaml"); err == nil {
		t.Error("ParseFormat(yaml) should fail")
	}
}

func TestInvalidOutputFlagIsRejected(t *testing.T) {
	root, _, _ := newCmd(func(*cobra.Command) error { return nil })
	root.SetArgs([]string{"child", "-o", "xml"})
	if err := root.Execute(); err == nil {
		t.Fatal("expected an error for -o xml")
	}
}

func TestPrintJSONModeWritesOnlyJSON(t *testing.T) {
	data := json.RawMessage(`[{"id":1,"name":"web <1>"}]`)
	tableCalled := false
	for _, args := range [][]string{{"-o", "json"}, {"--output=json"}, {"--json"}} {
		out, _ := run(t, func(cmd *cobra.Command) error {
			return Print(cmd, data, func() error { tableCalled = true; return nil })
		}, args...)

		var v []map[string]any
		if err := json.Unmarshal([]byte(out), &v); err != nil {
			t.Fatalf("%v: stdout is not JSON: %v\n%s", args, err, out)
		}
		if v[0]["name"] != "web <1>" {
			t.Fatalf("%v: unexpected content %v", args, v)
		}
		if !strings.Contains(out, `"web <1>"`) {
			t.Fatalf("%v: HTML should not be escaped: %s", args, out)
		}
	}
	if tableCalled {
		t.Fatal("table renderer must not run in json mode")
	}
}

func TestPrintTableModeCallsRenderer(t *testing.T) {
	out, _ := run(t, func(cmd *cobra.Command) error {
		return Print(cmd, []int{1}, func() error {
			cmd.Print("TABLE")
			return nil
		})
	})
	if out != "TABLE" {
		t.Fatalf("stdout = %q", out)
	}
}

func TestNilSliceIsEmptyArray(t *testing.T) {
	var buf bytes.Buffer
	var items []string
	if err := WriteJSON(&buf, items); err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(buf.String()) != "[]" {
		t.Fatalf("got %q, want []", buf.String())
	}
}

func TestDoneJSONEnvelope(t *testing.T) {
	out, _ := run(t, func(cmd *cobra.Command) error {
		return Done(cmd, "Server deleted", json.RawMessage(`{"id":5}`))
	}, "-o", "json")

	var res struct {
		Success bool            `json:"success"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	if !res.Success || res.Message != "Server deleted" || !strings.Contains(string(res.Data), `"id": 5`) {
		t.Fatalf("unexpected result: %+v", res)
	}
}

func TestDoneOmitsNullData(t *testing.T) {
	out, _ := run(t, func(cmd *cobra.Command) error {
		return Done(cmd, "ok", json.RawMessage("null"))
	}, "-o", "json")
	if strings.Contains(out, "data") {
		t.Fatalf("null data should be omitted: %s", out)
	}
}

func TestDoneTableModePrintsMessage(t *testing.T) {
	out, _ := run(t, func(cmd *cobra.Command) error {
		return Done(cmd, "Server deleted", nil)
	})
	if out != "Server deleted\n" {
		t.Fatalf("stdout = %q", out)
	}
}

func TestWarnGoesToStderr(t *testing.T) {
	out, errOut := run(t, func(cmd *cobra.Command) error {
		Warnf(cmd, "careful %d", 1)
		return JSON(cmd, map[string]int{"a": 1})
	}, "-o", "json")
	if !strings.Contains(errOut, "warning: careful 1") {
		t.Fatalf("stderr = %q", errOut)
	}
	if strings.Contains(out, "careful") {
		t.Fatalf("warning leaked to stdout: %q", out)
	}
}

func TestFormatOfWithoutFlagIsTable(t *testing.T) {
	if f := FormatOf(&cobra.Command{Use: "x"}); f != FormatTable {
		t.Fatalf("FormatOf = %q", f)
	}
	if f := FormatOf(nil); f != FormatTable {
		t.Fatalf("FormatOf(nil) = %q", f)
	}
}
