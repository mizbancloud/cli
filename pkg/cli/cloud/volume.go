package cloud

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/spf13/cobra"

	"github.com/mizbancloud/cli/pkg/api"
	"github.com/mizbancloud/cli/pkg/confirm"
	"github.com/mizbancloud/cli/pkg/output"
)

type Volume struct {
	ID        int    `json:"id"`
	Name      string `json:"name"`
	Size      int    `json:"size"`
	Status    string `json:"status"`
	ServerID  int    `json:"server_id"`
	CreatedAt string `json:"created_at"`
}

func NewVolumeCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "volume",
		Aliases: []string{"vol", "volumes"},
		Short:   "Manage volumes",
		Long:    "Create and manage block storage volumes.",
	}

	cmd.AddCommand(newVolumeListCmd())
	cmd.AddCommand(newVolumeCreateCmd())
	cmd.AddCommand(newVolumeGetCmd())
	cmd.AddCommand(newVolumeDeleteCmd())
	cmd.AddCommand(newVolumeAttachCmd())
	cmd.AddCommand(newVolumeDetachCmd())
	cmd.AddCommand(newVolumeResizeCmd())

	return cmd
}

func newVolumeListCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List all volumes",
		RunE: func(cmd *cobra.Command, args []string) error {
			client := api.NewClient()
			resp, err := client.Get("/v1/cloud/volumes")
			// The API answers HTTP 422 "No disks found" for an account without disks: an empty list.
			var apiErr *api.Error
			if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusUnprocessableEntity &&
				strings.Contains(strings.ToLower(apiErr.Message), "no disks found") {
				if output.IsJSON(cmd) {
					return output.JSON(cmd, json.RawMessage("[]"))
				}
				fmt.Println("No volumes found")
				return nil
			}
			if err != nil {
				return err
			}

			if output.IsJSON(cmd) {
				return output.JSON(cmd, resp.Data)
			}

			var volumes []Volume
			if err := json.Unmarshal(resp.Data, &volumes); err != nil {
				return fmt.Errorf("failed to parse volumes: %w", err)
			}

			if len(volumes) == 0 {
				fmt.Println("No volumes found")
				return nil
			}

			fmt.Printf("%-6s %-25s %-10s %-12s %-10s\n", "ID", "NAME", "SIZE(GB)", "STATUS", "SERVER")
			fmt.Println(strings.Repeat("-", 70))
			for _, v := range volumes {
				serverStr := "-"
				if v.ServerID > 0 {
					serverStr = fmt.Sprintf("%d", v.ServerID)
				}
				fmt.Printf("%-6d %-25s %-10d %-12s %-10s\n", v.ID, truncate(v.Name, 25), v.Size, v.Status, serverStr)
			}

			return nil
		},
	}

	return cmd
}

func newVolumeCreateCmd() *cobra.Command {
	var name string
	var size, datacenter int

	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a new volume",
		RunE: func(cmd *cobra.Command, args []string) error {
			client := api.NewClient()

			body := map[string]interface{}{
				"name":          name,
				"size":          size,
				"datacenter_id": datacenter,
			}

			resp, err := client.Post("/v1/cloud/volumes", body)
			if err != nil {
				return err
			}
			if output.IsJSON(cmd) {
				return output.Done(cmd, "Volume created", resp.Data)
			}

			var volume Volume
			if err := json.Unmarshal(resp.Data, &volume); err != nil {
				return fmt.Errorf("failed to parse volume: %w", err)
			}

			fmt.Printf("Volume created successfully!\n")
			fmt.Printf("ID: %d\n", volume.ID)
			fmt.Printf("Name: %s\n", volume.Name)
			fmt.Printf("Size: %d GB\n", volume.Size)

			return nil
		},
	}

	cmd.Flags().StringVar(&name, "name", "", "Volume name")
	cmd.Flags().IntVar(&size, "size", 10, "Volume size in GB")
	cmd.Flags().IntVar(&datacenter, "datacenter", 1, "Datacenter ID")

	cmd.MarkFlagRequired("name")

	return cmd
}

func newVolumeGetCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "get [volume-id]",
		Short: "Get volume details",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client := api.NewClient()
			resp, err := client.Get("/v1/cloud/volumes/" + args[0])
			if err != nil {
				return err
			}

			if output.IsJSON(cmd) {
				return output.JSON(cmd, resp.Data)
			}

			var volume Volume
			if err := json.Unmarshal(resp.Data, &volume); err != nil {
				return fmt.Errorf("failed to parse volume: %w", err)
			}

			fmt.Printf("ID:        %d\n", volume.ID)
			fmt.Printf("Name:      %s\n", volume.Name)
			fmt.Printf("Size:      %d GB\n", volume.Size)
			fmt.Printf("Status:    %s\n", volume.Status)
			fmt.Printf("Server ID: %d\n", volume.ServerID)
			fmt.Printf("Created:   %s\n", volume.CreatedAt)

			return nil
		},
	}

	return cmd
}

func newVolumeDeleteCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "delete [volume-id]",
		Short: "Delete a volume",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := confirm.Destructive(cmd, "permanently delete volume "+args[0]+" and its data", args[0]); err != nil {
				return err
			}

			client := api.NewClient()
			resp, err := client.Delete("/v1/cloud/volumes/" + args[0])
			if err != nil {
				return err
			}

			return output.Done(cmd, "Volume deleted successfully", resp.Data)
		},
	}

	confirm.AddFlags(cmd)

	return cmd
}

func newVolumeAttachCmd() *cobra.Command {
	var serverID int

	cmd := &cobra.Command{
		Use:   "attach [volume-id]",
		Short: "Attach volume to server",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client := api.NewClient()
			resp, err := client.Post("/v1/cloud/volumes/attach", map[string]interface{}{
				"volume_id": args[0],
				"server_id": serverID,
			})
			if err != nil {
				return err
			}

			return output.Done(cmd, "Volume attached successfully", resp.Data)
		},
	}

	cmd.Flags().IntVar(&serverID, "server", 0, "Server ID to attach to")
	cmd.MarkFlagRequired("server")

	return cmd
}

func newVolumeDetachCmd() *cobra.Command {
	var serverID int

	cmd := &cobra.Command{
		Use:   "detach [volume-id]",
		Short: "Detach volume from server",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := confirm.Destructive(cmd, fmt.Sprintf("detach volume %s from server %d", args[0], serverID), args[0]); err != nil {
				return err
			}

			client := api.NewClient()
			resp, err := client.Post("/v1/cloud/volumes/detach", map[string]interface{}{
				"volume_id": args[0],
				"server_id": serverID,
			})
			if err != nil {
				return err
			}

			return output.Done(cmd, "Volume detached successfully", resp.Data)
		},
	}

	cmd.Flags().IntVar(&serverID, "server", 0, "Server ID to detach from")
	cmd.MarkFlagRequired("server")

	confirm.AddFlags(cmd)

	return cmd
}

func newVolumeResizeCmd() *cobra.Command {
	var size int

	cmd := &cobra.Command{
		Use:   "resize [volume-id]",
		Short: "Resize volume",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client := api.NewClient()
			resp, err := client.Put("/v1/cloud/volumes/"+args[0], map[string]interface{}{
				"size": size,
			})
			if err != nil {
				return err
			}

			return output.Done(cmd, fmt.Sprintf("Volume resized to %d GB", size), resp.Data)
		},
	}

	cmd.Flags().IntVar(&size, "size", 0, "New size in GB")
	cmd.MarkFlagRequired("size")

	return cmd
}
