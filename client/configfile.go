package client

import (
	"os"
	"path/filepath"

	"github.com/BurntSushi/toml"
)

// saveConfigFile writes client.toml next to the state directory so the
// service runs without extra arguments after enrollment.
func (c *Client) saveConfigFile() error {
	path := c.configPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return tomlEncode(path, &c.cfg)
}

func (c *Client) configPath() string {
	return filepath.Join(c.cfg.StateDir, "client.toml")
}

// LoadClientConfig reads the client TOML config.
func LoadClientConfig(path string) (*ClientConfig, error) {
	cfg := &ClientConfig{}
	md, err := toml.DecodeFile(path, cfg)
	if err != nil {
		return nil, err
	}
	_ = md
	if cfg.StateDir == "" {
		cfg.StateDir = filepath.Dir(path)
	}
	return cfg, nil
}

func tomlEncode(path string, cfg *ClientConfig) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	enc := toml.NewEncoder(f)
	return enc.Encode(cfg)
}
