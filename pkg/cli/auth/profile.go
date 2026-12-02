package auth

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/mizbancloud/cli/pkg/api"
	"github.com/mizbancloud/cli/pkg/confirm"
	"github.com/mizbancloud/cli/pkg/output"
)

type Profile struct {
	ID          int    `json:"id"`
	Name        string `json:"name"`
	Email       string `json:"email"`
	PhoneNumber string `json:"phone_number"`
	NationalID  string `json:"national_id"`
	TFAEnabled  bool   `json:"tfa_enabled"`
}

func NewProfileCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "profile",
		Short: "Manage your profile",
		Long:  "View and manage your MizbanCloud profile settings.",
	}

	cmd.AddCommand(newProfileShowCmd())
	cmd.AddCommand(newProfileUpdateCmd())
	cmd.AddCommand(newAPIKeysCmd())

	return cmd
}

func newProfileShowCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "show",
		Short: "Show profile information",
		RunE: func(cmd *cobra.Command, args []string) error {
			client := api.NewClient()
			resp, err := client.Get("/v1/auth/profile")
			if err != nil {
				return err
			}

			if output.IsJSON(cmd) {
				return output.JSON(cmd, resp.Data)
			}

			var profile Profile
			if err := json.Unmarshal(resp.Data, &profile); err != nil {
				return fmt.Errorf("failed to parse profile: %w", err)
			}

			fmt.Printf("Name:        %s\n", profile.Name)
			fmt.Printf("Email:       %s\n", profile.Email)
			fmt.Printf("Phone:       %s\n", profile.PhoneNumber)
			fmt.Printf("2FA Enabled: %v\n", profile.TFAEnabled)

			return nil
		},
	}

	return cmd
}

func newProfileUpdateCmd() *cobra.Command {
	var name, phone string

	cmd := &cobra.Command{
		Use:   "update",
		Short: "Update profile information",
		RunE: func(cmd *cobra.Command, args []string) error {
			client := api.NewClient()

			body := map[string]string{}
			if name != "" {
				body["name"] = name
			}
			if phone != "" {
				body["phone_number"] = phone
			}

			if len(body) == 0 {
				return fmt.Errorf("no fields to update")
			}

			resp, err := client.Put("/v1/auth/profile", body)
			if err != nil {
				return err
			}

			return output.Done(cmd, "Profile updated successfully", resp.Data)
		},
	}

	cmd.Flags().StringVar(&name, "name", "", "Update name")
	cmd.Flags().StringVar(&phone, "phone", "", "Update phone number")

	return cmd
}

func newAPIKeysCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "api-keys",
		Short: "Manage API keys",
	}

	cmd.AddCommand(newAPIKeyListCmd())
	cmd.AddCommand(newAPIKeyCreateCmd())
	cmd.AddCommand(newAPIKeyDeleteCmd())

	return cmd
}

func newAPIKeyListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List API keys",
		Long:  "List API keys. Token values are masked; a token is only shown once, when it is created.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client := api.NewClient()
			resp, err := client.Get("/v1/auth/api-token")
			if err != nil {
				return err
			}

			var keys []map[string]any
			if err := json.Unmarshal(resp.Data, &keys); err != nil {
				return fmt.Errorf("failed to parse keys: %w", err)
			}
			for _, key := range keys {
				for _, field := range []string{"token", "plain_text_token", "plainTextToken", "access_token"} {
					if v, ok := key[field].(string); ok {
						key[field] = maskToken(v)
					}
				}
			}

			return output.Print(cmd, keys, func() error {
				if len(keys) == 0 {
					fmt.Println("No API keys found")
					return nil
				}

				fmt.Printf("%-6s %-24s %-16s %-20s\n", "ID", "NAME", "TOKEN", "CREATED")
				fmt.Println(strings.Repeat("-", 70))
				for _, key := range keys {
					fmt.Printf("%-6v %-24v %-16v %-20v\n", fieldOr(key, "id"), fieldOr(key, "name"), fieldOr(key, "token"), fieldOr(key, "created_at"))
				}
				return nil
			})
		},
	}
}

// maskToken keeps only a short prefix of a token so keys can be told apart.
func maskToken(t string) string {
	r := []rune(t)
	if len(r) <= 8 {
		return "****"
	}
	return string(r[:4]) + "****"
}

func fieldOr(m map[string]any, key string) any {
	if v, ok := m[key]; ok && v != nil {
		return v
	}
	return "-"
}

func newAPIKeyCreateCmd() *cobra.Command {
	var name string

	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create new API key",
		Long:  "Create an API key. The token is printed once on stdout; store it securely.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if name == "" {
				return fmt.Errorf("name is required")
			}

			client := api.NewClient()
			resp, err := client.Post("/v1/auth/api-token", map[string]string{"name": name})
			if err != nil {
				return err
			}

			var key struct {
				Token string `json:"token"`
			}
			if err := json.Unmarshal(resp.Data, &key); err != nil {
				return fmt.Errorf("failed to parse response: %w", err)
			}

			output.Warnf(cmd, "save this token now; it will not be shown again")
			return output.DoneWith(cmd, "API key created", resp.Data, func() error {
				fmt.Printf("API key created successfully!\nToken: %s\n", key.Token)
				return nil
			})
		},
	}

	cmd.Flags().StringVar(&name, "name", "", "Name for the API key")
	cmd.MarkFlagRequired("name")

	return cmd
}

func newAPIKeyDeleteCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "delete [key-id]",
		Short: "Delete (revoke) an API key",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := confirm.Destructive(cmd, "revoke API key "+args[0]+" (anything using it stops working)", args[0]); err != nil {
				return err
			}

			client := api.NewClient()
			resp, err := client.Delete("/v1/auth/api-token/" + args[0])
			if err != nil {
				return err
			}

			return output.Done(cmd, "API key deleted successfully", resp.Data)
		},
	}
	confirm.AddFlags(cmd)
	return cmd
}
