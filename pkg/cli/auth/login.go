package auth

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/mattn/go-isatty"
	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/mizbancloud/cli/pkg/api"
	"github.com/mizbancloud/cli/pkg/config"
	"github.com/mizbancloud/cli/pkg/output"
)

func NewLoginCmd() *cobra.Command {
	var token, apiURL string
	var tokenStdin bool

	cmd := &cobra.Command{
		Use:   "login",
		Short: "Login to MizbanCloud",
		Long: `Verify an API token and save it to the config file (~/.mizbancloud/config.yaml,
or $MIZBANCLOUD_CONFIG).

Create API tokens in the MizbanCloud panel. For automation prefer a read-only
token, and pass it through MIZBANCLOUD_API_TOKEN or --token-stdin rather than
--token (command-line arguments end up in shell history and process lists).

MIZBANCLOUD_API_TOKEN, when set, takes precedence over the saved token.`,
		Example: `  mizban login                                   # prompts for the token
  echo "$TOKEN" | mizban login --token-stdin
  mizban login --token "$TOKEN" --url https://auth.mizbancloud.com/api`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := config.GetConfig()

			switch {
			case tokenStdin:
				t, err := readTokenFrom(cmd.InOrStdin())
				if err != nil {
					return err
				}
				token = t
			case token != "":
				output.Warnf(cmd, "a token on the command line can leak through shell history and process lists; prefer --token-stdin or %s", config.EnvToken)
			default:
				t, err := promptToken(cmd)
				if err != nil {
					return err
				}
				token = t
			}

			token = strings.TrimSpace(token)
			if token == "" {
				return errors.New("token cannot be empty")
			}

			// --url wins over MIZBANCLOUD_API_URL, which wins over the config file.
			baseURL, _ := cfg.EffectiveBaseURL()
			if apiURL != "" {
				baseURL = strings.TrimRight(apiURL, "/")
			}

			resp, err := api.New(baseURL, token).Get("/v1/auth/profile")
			if err != nil {
				return fmt.Errorf("login failed: %w", err)
			}

			cfg.Token = token
			if apiURL != "" {
				cfg.BaseURL = baseURL
			}
			if err := cfg.Save(); err != nil {
				return fmt.Errorf("failed to save config: %w", err)
			}

			if _, src := cfg.EffectiveToken(); src == config.SourceEnv {
				output.Warnf(cmd, "%s is set and overrides the saved token", config.EnvToken)
			}

			profile, _ := api.ParseData[struct {
				Name  string `json:"name"`
				Email string `json:"email"`
			}](resp)
			return output.Done(cmd,
				fmt.Sprintf("Successfully logged in as %s (%s)", profile.Name, profile.Email),
				map[string]string{"name": profile.Name, "email": profile.Email, "config": config.Path()})
		},
	}

	cmd.Flags().StringVarP(&token, "token", "t", "", "API token (prefer --token-stdin or MIZBANCLOUD_API_TOKEN)")
	cmd.Flags().BoolVar(&tokenStdin, "token-stdin", false, "Read the API token from stdin")
	cmd.Flags().StringVar(&apiURL, "url", "", "API base URL to verify against and save (default "+config.DefaultBaseURL+")")
	cmd.MarkFlagsMutuallyExclusive("token", "token-stdin")

	return cmd
}

// readTokenFrom reads a token from r (the first non-empty line).
func readTokenFrom(r io.Reader) (string, error) {
	data, err := io.ReadAll(io.LimitReader(r, 64<<10))
	if err != nil {
		return "", fmt.Errorf("reading token from stdin: %w", err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		if t := strings.TrimSpace(line); t != "" {
			return t, nil
		}
	}
	return "", errors.New("no token received on stdin")
}

// promptToken asks for the token on the terminal without echoing it.
func promptToken(cmd *cobra.Command) (string, error) {
	f, ok := cmd.InOrStdin().(*os.File)
	if !ok || !(isatty.IsTerminal(f.Fd()) || isatty.IsCygwinTerminal(f.Fd())) {
		return "", errors.New("no token given and stdin is not a terminal: use --token-stdin (echo \"$TOKEN\" | mizban login --token-stdin) or set " + config.EnvToken)
	}
	if term.IsTerminal(int(f.Fd())) {
		fmt.Fprint(cmd.ErrOrStderr(), "Enter your API token: ")
		b, err := term.ReadPassword(int(f.Fd()))
		fmt.Fprintln(cmd.ErrOrStderr())
		if err != nil {
			return "", fmt.Errorf("reading token: %w", err)
		}
		return string(b), nil
	}
	// Cygwin/MSYS terminals (e.g. Git Bash) cannot hide the input.
	fmt.Fprint(cmd.ErrOrStderr(), "Enter your API token (input will be visible; --token-stdin avoids this): ")
	line, err := bufio.NewReader(f).ReadString('\n')
	if err != nil && line == "" {
		return "", fmt.Errorf("reading token: %w", err)
	}
	return line, nil
}

func NewLogoutCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "logout",
		Short: "Logout from MizbanCloud",
		Long:  "Remove the saved API token from the config file. MIZBANCLOUD_API_TOKEN, if set, is not affected.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := config.GetConfig()
			if err := cfg.Logout(); err != nil {
				return fmt.Errorf("failed to logout: %w", err)
			}
			if _, src := cfg.EffectiveToken(); src == config.SourceEnv {
				output.Warnf(cmd, "%s is still set in the environment and will keep being used", config.EnvToken)
			}
			return output.Done(cmd, "Successfully logged out", nil)
		},
	}
}
