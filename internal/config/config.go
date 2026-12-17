// Package config stores CLI contexts (name, endpoint, token) in a TOML file
// that is only readable by the current user.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/pelletier/go-toml/v2"
)

// Context is one named set of credentials.
type Context struct {
	Name     string `toml:"name"`
	Endpoint string `toml:"endpoint,omitempty"`
	Token    string `toml:"token"`
}

// Config is the content of the config file.
type Config struct {
	ActiveContext string    `toml:"active_context,omitempty"`
	Contexts      []Context `toml:"contexts"`

	path string
}

// DefaultPath returns $ZAPX_CONFIG or <user config dir>/zapx/config.toml.
func DefaultPath() (string, error) {
	if p := os.Getenv("ZAPX_CONFIG"); p != "" {
		return p, nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "zapx", "config.toml"), nil
}

// Load reads the config file. A missing file gives an empty config.
func Load(path string) (*Config, error) {
	c := &Config{path: path}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return nil, err
	}
	if err := toml.Unmarshal(b, c); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	c.path = path
	return c, nil
}

// Path returns the file path.
func (c *Config) Path() string { return c.path }

// Save writes the file with mode 0600 (directory 0700).
func (c *Config) Save() error {
	if err := os.MkdirAll(filepath.Dir(c.path), 0o700); err != nil {
		return err
	}
	sort.Slice(c.Contexts, func(i, j int) bool { return c.Contexts[i].Name < c.Contexts[j].Name })
	b, err := toml.Marshal(c)
	if err != nil {
		return err
	}
	tmp := c.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, c.path)
}

// Get returns the context with the name.
func (c *Config) Get(name string) *Context {
	for i := range c.Contexts {
		if c.Contexts[i].Name == name {
			return &c.Contexts[i]
		}
	}
	return nil
}

// Upsert adds or replaces a context.
func (c *Config) Upsert(ctx Context) {
	if cur := c.Get(ctx.Name); cur != nil {
		*cur = ctx
		return
	}
	c.Contexts = append(c.Contexts, ctx)
}

// Delete removes a context. It reports whether it existed.
func (c *Config) Delete(name string) bool {
	for i := range c.Contexts {
		if c.Contexts[i].Name == name {
			c.Contexts = append(c.Contexts[:i], c.Contexts[i+1:]...)
			if c.ActiveContext == name {
				c.ActiveContext = ""
			}
			return true
		}
	}
	return false
}
