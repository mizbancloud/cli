package cli

import (
	"fmt"
	"runtime"

	"github.com/spf13/cobra"

	"github.com/mizbancloud/cli/pkg/config"
	"github.com/mizbancloud/cli/pkg/output"
)

// setupRoot adds the global flags and built-in commands to the root command.
func setupRoot(root *cobra.Command) {
	root.SetVersionTemplate("mizban {{.Version}}\n")
	output.AddFlags(root)
	root.AddCommand(newVersionCmd())
}

type versionInfo struct {
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	BuildDate string `json:"build_date"`
	Go        string `json:"go"`
	Platform  string `json:"platform"`
}

func newVersionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Show version, commit and build date",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			v, c, d := config.BuildInfo()
			info := versionInfo{
				Version:   v,
				Commit:    c,
				BuildDate: d,
				Go:        runtime.Version(),
				Platform:  runtime.GOOS + "/" + runtime.GOARCH,
			}
			return output.Print(cmd, info, func() error {
				_, err := fmt.Fprintf(cmd.OutOrStdout(), "mizban %s\n", config.VersionString())
				return err
			})
		},
	}
}
