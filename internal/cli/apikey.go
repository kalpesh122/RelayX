package cli

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/olekukonko/tablewriter"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// APIKey represents an API key
type APIKey struct {
	ID        string     `json:"id"`
	TenantID  string     `json:"tenant_id"`
	Name      string     `json:"name"`
	Prefix    string     `json:"prefix"`
	Scopes    []string   `json:"scopes"`
	Status    string     `json:"status"`
	LastUsed  *time.Time `json:"last_used,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

// CreateAPIKeyResponse represents the response when creating an API key
type CreateAPIKeyResponse struct {
	APIKey
	Secret string `json:"secret"` // Only returned on creation
}

// NewAPIKeyCommand creates the API key command
func NewAPIKeyCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "apikey",
		Aliases: []string{"key", "keys"},
		Short:   "Manage API keys",
		Long:    "Commands for managing RelayX API keys",
	}

	cmd.AddCommand(NewAPIKeyListCommand())
	cmd.AddCommand(NewAPIKeyGetCommand())
	cmd.AddCommand(NewAPIKeyCreateCommand())
	cmd.AddCommand(NewAPIKeyUpdateCommand())
	cmd.AddCommand(NewAPIKeyDeleteCommand())
	cmd.AddCommand(NewAPIKeyRotateCommand())

	return cmd
}

// NewAPIKeyListCommand creates the API key list command
func NewAPIKeyListCommand() *cobra.Command {
	var (
		tenantID string
		limit    int
		offset   int
		status   string
	)

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List API keys",
		Long:  "List API keys with optional filtering",
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := NewClient()
			if err != nil {
				return err
			}

			params := map[string]string{}
			if tenantID != "" {
				params["tenant_id"] = tenantID
			}
			if status != "" {
				params["status"] = status
			}
			if limit > 0 {
				params["limit"] = fmt.Sprintf("%d", limit)
			}
			if offset > 0 {
				params["offset"] = fmt.Sprintf("%d", offset)
			}

			var response struct {
				APIKeys []APIKey `json:"api_keys"`
				PaginatedResponse
			}

			if err := client.Get(context.Background(), "/v1/admin/api-keys", &response); err != nil {
				return err
			}

			return outputAPIKeys(response.APIKeys, viper.GetString("output"))
		},
	}

	cmd.Flags().StringVarP(&tenantID, "tenant-id", "t", "", "Filter by tenant ID")
	cmd.Flags().IntVarP(&limit, "limit", "l", 50, "Number of API keys to return")
	cmd.Flags().IntVar(&offset, "offset", 0, "Number of API keys to skip")
	cmd.Flags().StringVarP(&status, "status", "s", "", "Filter by status")

	return cmd
}

// NewAPIKeyGetCommand creates the API key get command
func NewAPIKeyGetCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "get <api-key-id>",
		Short: "Get API key details",
		Long:  "Get detailed information about a specific API key",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := NewClient()
			if err != nil {
				return err
			}

			keyID := args[0]
			var apiKey APIKey

			if err := client.Get(context.Background(), "/v1/admin/api-keys/"+keyID, &apiKey); err != nil {
				return err
			}

			return outputAPIKeys([]APIKey{apiKey}, viper.GetString("output"))
		},
	}

	return cmd
}

// NewAPIKeyCreateCommand creates the API key create command
func NewAPIKeyCreateCommand() *cobra.Command {
	var (
		tenantID  string
		name      string
		scopes    []string
		expiresIn string
	)

	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a new API key",
		Long:  "Create a new API key for a tenant with specified scopes",
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := NewClient()
			if err != nil {
				return err
			}

			request := map[string]interface{}{
				"tenant_id": tenantID,
				"name":      name,
				"scopes":    scopes,
			}

			if expiresIn != "" {
				duration, err := time.ParseDuration(expiresIn)
				if err != nil {
					return fmt.Errorf("invalid expires-in duration: %w", err)
				}
				expiresAt := time.Now().Add(duration)
				request["expires_at"] = expiresAt.Format(time.RFC3339)
			}

			var response CreateAPIKeyResponse
			if err := client.Post(context.Background(), "/v1/admin/api-keys", request, &response); err != nil {
				return err
			}

			fmt.Printf("Created API key: %s\n", response.ID)
			fmt.Printf("Secret (save this, it won't be shown again): %s\n", response.Secret)
			fmt.Println()

			return outputAPIKeys([]APIKey{response.APIKey}, viper.GetString("output"))
		},
	}

	cmd.Flags().StringVarP(&tenantID, "tenant-id", "t", "", "Tenant ID (required)")
	cmd.Flags().StringVarP(&name, "name", "n", "", "API key name (required)")
	cmd.Flags().StringSliceVarP(&scopes, "scopes", "s", []string{"ingest", "manage"}, "API key scopes")
	cmd.Flags().StringVar(&expiresIn, "expires-in", "", "Expiration time (e.g., 24h, 30d, 1y)")

	cmd.MarkFlagRequired("tenant-id")
	cmd.MarkFlagRequired("name")

	return cmd
}

// NewAPIKeyUpdateCommand creates the API key update command
func NewAPIKeyUpdateCommand() *cobra.Command {
	var (
		name   string
		status string
		scopes []string
	)

	cmd := &cobra.Command{
		Use:   "update <api-key-id>",
		Short: "Update an API key",
		Long:  "Update API key properties",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := NewClient()
			if err != nil {
				return err
			}

			keyID := args[0]
			request := make(map[string]interface{})

			if name != "" {
				request["name"] = name
			}
			if status != "" {
				request["status"] = status
			}
			if len(scopes) > 0 {
				request["scopes"] = scopes
			}

			var apiKey APIKey
			if err := client.Put(context.Background(), "/v1/admin/api-keys/"+keyID, request, &apiKey); err != nil {
				return err
			}

			fmt.Printf("Updated API key: %s\n", apiKey.ID)
			return outputAPIKeys([]APIKey{apiKey}, viper.GetString("output"))
		},
	}

	cmd.Flags().StringVarP(&name, "name", "n", "", "API key name")
	cmd.Flags().StringVarP(&status, "status", "s", "", "API key status (active, revoked)")
	cmd.Flags().StringSliceVar(&scopes, "scopes", nil, "API key scopes")

	return cmd
}

// NewAPIKeyDeleteCommand creates the API key delete command
func NewAPIKeyDeleteCommand() *cobra.Command {
	var confirm bool

	cmd := &cobra.Command{
		Use:   "delete <api-key-id>",
		Short: "Delete an API key",
		Long:  "Delete (revoke) an API key permanently",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !confirm {
				fmt.Print("Are you sure you want to delete this API key? This action cannot be undone. (y/N): ")
				var response string
				fmt.Scanln(&response)
				if response != "y" && response != "Y" {
					fmt.Println("Cancelled")
					return nil
				}
			}

			client, err := NewClient()
			if err != nil {
				return err
			}

			keyID := args[0]
			if err := client.Delete(context.Background(), "/v1/admin/api-keys/"+keyID); err != nil {
				return err
			}

			fmt.Printf("Deleted API key: %s\n", keyID)
			return nil
		},
	}

	cmd.Flags().BoolVar(&confirm, "confirm", false, "Skip confirmation prompt")

	return cmd
}

// NewAPIKeyRotateCommand creates the API key rotate command
func NewAPIKeyRotateCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "rotate <api-key-id>",
		Short: "Rotate an API key",
		Long:  "Generate a new secret for an existing API key",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := NewClient()
			if err != nil {
				return err
			}

			keyID := args[0]
			var response CreateAPIKeyResponse
			if err := client.Post(context.Background(), "/v1/admin/api-keys/"+keyID+"/rotate", nil, &response); err != nil {
				return err
			}

			fmt.Printf("Rotated API key: %s\n", response.ID)
			fmt.Printf("New secret (save this, it won't be shown again): %s\n", response.Secret)
			fmt.Println()

			return outputAPIKeys([]APIKey{response.APIKey}, viper.GetString("output"))
		},
	}

	return cmd
}

// outputAPIKeys outputs API keys in the specified format
func outputAPIKeys(keys []APIKey, format string) error {
	switch format {
	case "json":
		return outputJSON(keys)
	case "yaml":
		return outputYAML(keys)
	default:
		return outputAPIKeysTable(keys)
	}
}

// outputAPIKeysTable outputs API keys in table format
func outputAPIKeysTable(keys []APIKey) error {
	table := tablewriter.NewWriter(os.Stdout)
	table.Header("ID", "Name", "Tenant ID", "Prefix", "Scopes", "Status", "Last Used", "Created")

	for _, key := range keys {
		lastUsed := "Never"
		if key.LastUsed != nil {
			lastUsed = key.LastUsed.Format("2006-01-02 15:04")
		}

		table.Append(
			key.ID,
			key.Name,
			key.TenantID,
			key.Prefix,
			strings.Join(key.Scopes, ","),
			key.Status,
			lastUsed,
			key.CreatedAt.Format("2006-01-02 15:04"),
		)
	}

	return table.Render()
}
