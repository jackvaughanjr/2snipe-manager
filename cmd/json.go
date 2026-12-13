package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

var jsonOutput bool

func init() {
	for _, cmd := range []*cobra.Command{listCmd, statusCmd, installCmd, runCmd, upgradeCmd} {
		cmd.Flags().BoolVar(&jsonOutput, "json", false, "write the command result as JSON without prompting")
		cmd.SetFlagErrorFunc(jsonFlagError)
	}

	// Initializers run after flag parsing but before positional argument validation.
	cobra.OnInitialize(func() {
		if jsonOutput {
			rootCmd.SilenceErrors = true
			rootCmd.SilenceUsage = true
			noInteractive = true
		}
	})
}

// Flag parsing can stop before reaching --json or running the initializers.
func jsonFlagError(cmd *cobra.Command, err error) error {
	for _, arg := range os.Args[1:] {
		if arg == "--" {
			break
		}
		if arg == "--json" {
			jsonOutput = true
		} else if value, ok := strings.CutPrefix(arg, "--json="); ok {
			enabled, parseErr := strconv.ParseBool(value)
			jsonOutput = enabled || parseErr != nil
		}
	}
	if jsonOutput {
		cmd.SilenceErrors = true
		cmd.SilenceUsage = true
	}
	return err
}

func writeJSON(cmd *cobra.Command, result any) error {
	return json.NewEncoder(cmd.OutOrStdout()).Encode(result)
}

func progressf(format string, args ...any) {
	if !jsonOutput {
		fmt.Printf(format, args...)
	}
}

func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

type errorResult struct {
	Error string `json:"error"`
}

type listResult struct {
	Name             string `json:"name"`
	Version          string `json:"version"`
	Category         string `json:"category"`
	Description      string `json:"description"`
	Installed        bool   `json:"installed"`
	InstalledVersion string `json:"installed_version"`
	UpdateAvailable  bool   `json:"update_available"`
}

type statusResult struct {
	Name          string  `json:"name"`
	Version       string  `json:"version"`
	Enabled       bool    `json:"enabled"`
	Schedule      string  `json:"schedule"`
	LastRunAt     *string `json:"last_run_at"`
	LastRunResult *string `json:"last_run_result"`
}

type installResult struct {
	Name         string  `json:"name"`
	Version      string  `json:"version"`
	CloudRunJob  *string `json:"cloud_run_job"`
	SchedulerJob *string `json:"scheduler_job"`
}

type runResult struct {
	Status      string  `json:"status"`
	ExecutionID *string `json:"execution_id"`
	Operation   *string `json:"operation"`
}

type upgradeResult struct {
	Name          string  `json:"name"`
	BeforeVersion string  `json:"before_version"`
	TargetVersion string  `json:"target_version"`
	AfterVersion  string  `json:"after_version"`
	Result        string  `json:"result"`
	Error         *string `json:"error"`
}
