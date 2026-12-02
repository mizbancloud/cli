package cli

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/mizbancloud/cli/pkg/config"
	mizbanmcp "github.com/mizbancloud/cli/pkg/mcp"
)

func newMCPCmd() *cobra.Command {
	var (
		readOnly bool
		tools    []string
		timeout  time.Duration
	)
	cmd := &cobra.Command{
		Use:   "mcp",
		Short: "Run an MCP server (stdio) so AI agents can manage MizbanCloud",
		Long:  mizbanmcp.HelpText(),
		Example: "  claude mcp add mizbancloud --env MIZBANCLOUD_API_TOKEN=<token> -- mizban mcp\n" +
			"  mizban mcp --read-only\n" +
			"  mizban mcp --tools list_domains,list_dns_records,api_get",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			// stdout carries the protocol: every log line goes to stderr.
			logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))

			cfg := config.GetConfig()
			creds, err := mizbanmcp.ResolveCredentials(os.Getenv, cfg.Token, cfg.BaseURL)
			if err != nil {
				return err
			}
			if creds.Token == "" {
				logger.Warn("no API token: set " + mizbanmcp.EnvAPIToken + " in the MCP client configuration or run `mizban login`")
			}
			if term.IsTerminal(int(os.Stdin.Fd())) {
				logger.Info("mizban mcp speaks MCP (JSON-RPC) on stdin/stdout and is meant to be started by an AI client; see `mizban mcp --help`. Press Ctrl+C to stop.")
			}

			ctx, stop := signal.NotifyContext(contextOf(cmd), os.Interrupt, syscall.SIGTERM)
			defer stop()
			return mizbanmcp.Run(ctx, mizbanmcp.Options{
				Version:     config.Version,
				Credentials: creds,
				ReadOnly:    readOnly,
				Tools:       tools,
				Timeout:     timeout,
				Logger:      logger,
			})
		},
	}
	cmd.Flags().BoolVar(&readOnly, "read-only", false, "expose only tools that never change anything")
	cmd.Flags().StringSliceVar(&tools, "tools", nil, "comma-separated allowlist of tool names to expose")
	cmd.Flags().DurationVar(&timeout, "timeout", mizbanmcp.DefaultTimeout, "timeout of each MizbanCloud API call")
	return cmd
}

func contextOf(cmd *cobra.Command) context.Context {
	if ctx := cmd.Context(); ctx != nil {
		return ctx
	}
	return context.Background()
}
