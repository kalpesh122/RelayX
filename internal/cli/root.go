package cli

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// VersionInfo contains build information
type VersionInfo struct {
	Version string
	Commit  string
	Date    string
}

// GlobalFlags contains flags available to all commands
type GlobalFlags struct {
	ConfigFile string
	APIURL     string
	APIKey     string
	Output     string
	Verbose    bool
}

var globalFlags = &GlobalFlags{}

// NewRootCommand creates the root CLI command
func NewRootCommand(version *VersionInfo) *cobra.Command {
	rootCmd := &cobra.Command{
		Use:   "relayx-cli",
		Short: "RelayX CLI - Manage your event delivery platform",
		Long: `RelayX CLI is a command-line tool for managing your RelayX event delivery platform.
It provides commands for managing tenants, API keys, endpoints, subscriptions, and monitoring delivery status.`,
		Version: fmt.Sprintf("%s (commit %s, built %s)", version.Version, version.Commit, version.Date),
		PersistentPreRun: func(cmd *cobra.Command, args []string) {
			// Initialize configuration
			initConfig()
		},
	}

	// Add global flags
	rootCmd.PersistentFlags().StringVarP(&globalFlags.ConfigFile, "config", "c", "", "config file (default is $HOME/.relayx-cli.yaml)")
	rootCmd.PersistentFlags().StringVar(&globalFlags.APIURL, "api-url", "http://localhost:8080", "RelayX API URL")
	rootCmd.PersistentFlags().StringVar(&globalFlags.APIKey, "api-key", "", "RelayX API key")
	rootCmd.PersistentFlags().StringVarP(&globalFlags.Output, "output", "o", "table", "Output format (table, json, yaml)")
	rootCmd.PersistentFlags().BoolVarP(&globalFlags.Verbose, "verbose", "v", false, "Verbose output")

	// Bind flags to viper
	viper.BindPFlag("api-url", rootCmd.PersistentFlags().Lookup("api-url"))
	viper.BindPFlag("api-key", rootCmd.PersistentFlags().Lookup("api-key"))
	viper.BindPFlag("output", rootCmd.PersistentFlags().Lookup("output"))
	viper.BindPFlag("verbose", rootCmd.PersistentFlags().Lookup("verbose"))

	// Add subcommands
	rootCmd.AddCommand(NewTenantCommand())
	rootCmd.AddCommand(NewAPIKeyCommand())
	rootCmd.AddCommand(NewEndpointCommand())
	rootCmd.AddCommand(NewSubscriptionCommand())
	rootCmd.AddCommand(NewEventCommand())
	rootCmd.AddCommand(NewDeliveryCommand())
	rootCmd.AddCommand(NewDLQCommand())
	rootCmd.AddCommand(NewReplayCommand())
	rootCmd.AddCommand(NewConfigCommand())

	return rootCmd
}

// initConfig reads in config file and ENV variables
func initConfig() {
	if globalFlags.ConfigFile != "" {
		// Use config file from the flag
		viper.SetConfigFile(globalFlags.ConfigFile)
	} else {
		// Find home directory
		home, err := os.UserHomeDir()
		if err == nil {
			// Search config in home directory
			viper.AddConfigPath(home)
			viper.SetConfigType("yaml")
			viper.SetConfigName(".relayx-cli")
		}
	}

	// Environment variables
	viper.SetEnvPrefix("RELAYX")
	viper.AutomaticEnv()

	// Read config file
	if err := viper.ReadInConfig(); err == nil && globalFlags.Verbose {
		fmt.Printf("Using config file: %s\n", viper.ConfigFileUsed())
	}
}
