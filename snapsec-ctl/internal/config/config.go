package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

const (
	DefaultAdminURL   = "https://admin.snapsec.co"
	DefaultChannel    = "stable"
	DefaultInstallDir = "/opt/snapsec"
	SystemConfigPath  = "/etc/snapsec/snapsec-ctl.json"
)

var (
	Version = "dev"
	Commit  = "none"
	Date    = "unknown"
)

type Config struct {
	AdminURL         string `json:"adminUrl"`
	DeploymentToken  string `json:"deploymentToken"`
	Channel          string `json:"channel"`
	InstallDir       string `json:"installDir"`
	InstalledVersion string `json:"installedVersion,omitempty"`
}

func ResolvePath() string {
	if os.Geteuid() == 0 {
		return SystemConfigPath
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return SystemConfigPath
	}
	return filepath.Join(home, ".snapsec", "snapsec-ctl.json")
}

func Load() (*Config, error) {
	p := ResolvePath()
	data, err := os.ReadFile(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return &Config{
				AdminURL:   DefaultAdminURL,
				Channel:    DefaultChannel,
				InstallDir: DefaultInstallDir,
			}, nil
		}
		return nil, err
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}
	if cfg.AdminURL == "" {
		cfg.AdminURL = DefaultAdminURL
	}
	if cfg.Channel == "" {
		cfg.Channel = DefaultChannel
	}
	if cfg.InstallDir == "" {
		cfg.InstallDir = DefaultInstallDir
	}
	return &cfg, nil
}

func Save(cfg *Config) error {
	p := ResolvePath()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(p, data, 0o600)
}

func Remove() error {
	p := ResolvePath()
	err := os.Remove(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
