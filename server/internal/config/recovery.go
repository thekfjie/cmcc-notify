package config

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"gopkg.in/yaml.v3"
)

// RecoveryLayout locates the files and environment variables owned by an instance.
type RecoveryLayout struct {
	Config   string   `json:"config"`
	State    string   `json:"state,omitempty"`
	Secrets  []string `json:"secrets"`
	EnvNames []string `json:"environment_variables"`
}

// DiscoverRecovery uses the same state overlay and working-directory rules as Load.
func DiscoverRecovery(path string) (RecoveryLayout, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return RecoveryLayout{}, err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return RecoveryLayout{}, fmt.Errorf("read instance configuration: %w", err)
	}
	var cfg Config
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		return RecoveryLayout{}, fmt.Errorf("invalid instance configuration YAML")
	}
	layout := RecoveryLayout{Config: path, Secrets: []string{}, EnvNames: []string{}}
	if cfg.StateFile != "" {
		state, err := loadState(cfg.StateFile)
		if err != nil && !os.IsNotExist(err) {
			return RecoveryLayout{}, fmt.Errorf("cannot read the configured instance state")
		}
		if err == nil {
			layout.State, err = filepath.Abs(cfg.StateFile)
			if err != nil {
				return RecoveryLayout{}, err
			}
			cfg.Accounts = state.Accounts
			cfg.Applications = state.Applications
		}
	}
	paths := map[string]bool{}
	envs := map[string]bool{}
	add := func(file, environment string) error {
		if file != "" {
			fullPath, err := filepath.Abs(file)
			if err != nil {
				return err
			}
			paths[fullPath] = true
		}
		if environment != "" {
			envs[environment] = true
		}
		return nil
	}
	if err := add(cfg.AuthTokenFile, cfg.AuthTokenEnv); err != nil {
		return RecoveryLayout{}, err
	}
	for _, account := range cfg.Accounts {
		if err := add(account.APIKeyFile, account.APIKeyEnv); err != nil {
			return RecoveryLayout{}, err
		}
	}
	for _, application := range cfg.Applications {
		if err := add(application.TokenFile, application.TokenEnv); err != nil {
			return RecoveryLayout{}, err
		}
	}
	for path := range paths {
		layout.Secrets = append(layout.Secrets, path)
	}
	for name := range envs {
		layout.EnvNames = append(layout.EnvNames, name)
	}
	sort.Strings(layout.Secrets)
	sort.Strings(layout.EnvNames)
	return layout, nil
}
