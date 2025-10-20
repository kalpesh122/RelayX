package cli

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/olekukonko/tablewriter"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// Tenant represents a tenant
type Tenant struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
	Settings  struct {
		RateLimit    int  `json:"rate_limit"`
		Burst        int  `json:"burst"`
		WebhookLimit int  `json:"webhook_limit"`
		Enabled      bool `json:"enabled"`
	} `json:"settings"`
}

// NewTenantCommand creates the tenant command
func NewTenantCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "tenant",
		Short: "Manage tenants",
		Long:  "Commands for managing RelayX tenants",
	}

	cmd.AddCommand(NewTenantListCommand())
	cmd.AddCommand(NewTenantGetCommand())
	cmd.AddCommand(NewTenantCreateCommand())
	cmd.AddCommand(NewTenantUpdateCommand())
	cmd.AddCommand(NewTenantDeleteCommand())

	return cmd
}

// NewTenantListCommand creates the tenant list command
func NewTenantListCommand() *cobra.Command {
	var (
		limit  int
		offset int
		status string
	)

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List tenants",
		Long:  "List all tenants with optional filtering",
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := NewClient()
			if err != nil {
				return err
			}

			params := map[string]string{}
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
				Tenants []Tenant `json:"tenants"`
				PaginatedResponse
			}

			if err := client.Get(context.Background(), "/v1/admin/tenants", &response); err != nil {
				return err
			}

			return outputTenants(response.Tenants, viper.GetString("output"))
		},
	}

	cmd.Flags().IntVarP(&limit, "limit", "l", 50, "Number of tenants to return")
	cmd.Flags().IntVar(&offset, "offset", 0, "Number of tenants to skip")
	cmd.Flags().StringVarP(&status, "status", "s", "", "Filter by status (active, suspended, etc.)")

	return cmd
}

// NewTenantGetCommand creates the tenant get command
func NewTenantGetCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "get <tenant-id>",
		Short: "Get tenant details",
		Long:  "Get detailed information about a specific tenant",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := NewClient()
			if err != nil {
				return err
			}

			tenantID := args[0]
			var tenant Tenant

			if err := client.Get(context.Background(), "/v1/admin/tenants/"+tenantID, &tenant); err != nil {
				return err
			}

			return outputTenants([]Tenant{tenant}, viper.GetString("output"))
		},
	}

	return cmd
}

// NewTenantCreateCommand creates the tenant create command
func NewTenantCreateCommand() *cobra.Command {
	var (
		name         string
		rateLimit    int
		burst        int
		webhookLimit int
	)

	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a new tenant",
		Long:  "Create a new tenant with the specified configuration",
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := NewClient()
			if err != nil {
				return err
			}

			request := map[string]interface{}{
				"name": name,
				"settings": map[string]interface{}{
					"rate_limit":    rateLimit,
					"burst":         burst,
					"webhook_limit": webhookLimit,
					"enabled":       true,
				},
			}

			var tenant Tenant
			if err := client.Post(context.Background(), "/v1/admin/tenants", request, &tenant); err != nil {
				return err
			}

			fmt.Printf("Created tenant: %s\n", tenant.ID)
			return outputTenants([]Tenant{tenant}, viper.GetString("output"))
		},
	}

	cmd.Flags().StringVarP(&name, "name", "n", "", "Tenant name (required)")
	cmd.Flags().IntVar(&rateLimit, "rate-limit", 1000, "Rate limit (requests per second)")
	cmd.Flags().IntVar(&burst, "burst", 2000, "Burst limit")
	cmd.Flags().IntVar(&webhookLimit, "webhook-limit", 100, "Webhook limit")

	cmd.MarkFlagRequired("name")

	return cmd
}

// NewTenantUpdateCommand creates the tenant update command
func NewTenantUpdateCommand() *cobra.Command {
	var (
		name         string
		status       string
		rateLimit    int
		burst        int
		webhookLimit int
	)

	cmd := &cobra.Command{
		Use:   "update <tenant-id>",
		Short: "Update a tenant",
		Long:  "Update tenant configuration",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := NewClient()
			if err != nil {
				return err
			}

			tenantID := args[0]
			request := make(map[string]interface{})
			settings := make(map[string]interface{})

			if name != "" {
				request["name"] = name
			}
			if status != "" {
				request["status"] = status
			}
			if rateLimit > 0 {
				settings["rate_limit"] = rateLimit
			}
			if burst > 0 {
				settings["burst"] = burst
			}
			if webhookLimit > 0 {
				settings["webhook_limit"] = webhookLimit
			}

			if len(settings) > 0 {
				request["settings"] = settings
			}

			var tenant Tenant
			if err := client.Put(context.Background(), "/v1/admin/tenants/"+tenantID, request, &tenant); err != nil {
				return err
			}

			fmt.Printf("Updated tenant: %s\n", tenant.ID)
			return outputTenants([]Tenant{tenant}, viper.GetString("output"))
		},
	}

	cmd.Flags().StringVarP(&name, "name", "n", "", "Tenant name")
	cmd.Flags().StringVarP(&status, "status", "s", "", "Tenant status")
	cmd.Flags().IntVar(&rateLimit, "rate-limit", 0, "Rate limit (requests per second)")
	cmd.Flags().IntVar(&burst, "burst", 0, "Burst limit")
	cmd.Flags().IntVar(&webhookLimit, "webhook-limit", 0, "Webhook limit")

	return cmd
}

// NewTenantDeleteCommand creates the tenant delete command
func NewTenantDeleteCommand() *cobra.Command {
	var confirm bool

	cmd := &cobra.Command{
		Use:   "delete <tenant-id>",
		Short: "Delete a tenant",
		Long:  "Delete a tenant and all associated resources",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !confirm {
				fmt.Print("Are you sure you want to delete this tenant? This action cannot be undone. (y/N): ")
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

			tenantID := args[0]
			if err := client.Delete(context.Background(), "/v1/admin/tenants/"+tenantID); err != nil {
				return err
			}

			fmt.Printf("Deleted tenant: %s\n", tenantID)
			return nil
		},
	}

	cmd.Flags().BoolVar(&confirm, "confirm", false, "Skip confirmation prompt")

	return cmd
}

// outputTenants outputs tenants in the specified format
func outputTenants(tenants []Tenant, format string) error {
	switch format {
	case "json":
		return outputJSON(tenants)
	case "yaml":
		return outputYAML(tenants)
	default:
		return outputTenantsTable(tenants)
	}
}

// outputTenantsTable outputs tenants in table format
func outputTenantsTable(tenants []Tenant) error {
	table := tablewriter.NewWriter(os.Stdout)
	table.Header("ID", "Name", "Status", "Rate Limit", "Burst", "Webhook Limit", "Created")

	for _, tenant := range tenants {
		table.Append(
			tenant.ID,
			tenant.Name,
			tenant.Status,
			fmt.Sprintf("%d", tenant.Settings.RateLimit),
			fmt.Sprintf("%d", tenant.Settings.Burst),
			fmt.Sprintf("%d", tenant.Settings.WebhookLimit),
			tenant.CreatedAt.Format("2006-01-02 15:04:05"),
		)
	}

	return table.Render()
}
