package config

import (
	"fmt"
	"net/url"
	"os"

	"github.com/pelletier/go-toml/v2"
)

type Config struct {
	Server  ServerConfig  `toml:"server"`
	Limiter LimiterConfig `toml:"limiter"`
}

type ServerConfig struct {
	Listen                   string   `toml:"listen"`
	Upstream                 string   `toml:"upstream"`
	ResponseHeaderTimeoutSec int      `toml:"response_header_timeout_sec"`
	ProtectedPrefixes        []string `toml:"protected_prefixes"`
}

type LimiterConfig struct {
	Default DefaultLimitSpec `toml:"default"`
	Rules   []RuleConfig     `toml:"rules"`
}

type DefaultLimitSpec struct {
	MaxConcurrent   int `toml:"max_concurrent"`
	MaxQueue        int `toml:"max_queue"`
	QueueTimeoutSec int `toml:"queue_timeout_sec"`
}

type RuleConfig struct {
	Name              string `toml:"name"`
	Key               string `toml:"key"`
	KeyPrefix         string `toml:"key_prefix"`
	SharePool         bool   `toml:"share_pool"`
	MaxConcurrent     int    `toml:"max_concurrent"`
	MaxQueue          int    `toml:"max_queue"`
	QueueTimeoutSec   int    `toml:"queue_timeout_sec"`
	UserHeader        string `toml:"user_header"`
	UserMaxConcurrent int    `toml:"user_max_concurrent"`
	UserMaxQueue      int    `toml:"user_max_queue"`
}

func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config %q: %w", path, err)
	}

	cfg := &Config{}
	if err := toml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("unmarshal config %q: %w", path, err)
	}

	if v := os.Getenv("AI_GUARD_LISTEN"); v != "" {
		cfg.Server.Listen = v
	}
	if v := os.Getenv("AI_GUARD_UPSTREAM"); v != "" {
		cfg.Server.Upstream = v
	}

	if err := cfg.applyDefaultsAndValidate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func (c *Config) applyDefaultsAndValidate() error {
	if c.Server.Listen == "" {
		c.Server.Listen = ":8080"
	}
	if c.Server.Upstream == "" {
		return fmt.Errorf("server.upstream is required")
	}
	if _, err := url.ParseRequestURI(c.Server.Upstream); err != nil {
		return fmt.Errorf("invalid server.upstream %q: %w", c.Server.Upstream, err)
	}
	if c.Server.ResponseHeaderTimeoutSec <= 0 {
		c.Server.ResponseHeaderTimeoutSec = 180
	}
	if len(c.Server.ProtectedPrefixes) == 0 {
		c.Server.ProtectedPrefixes = []string{"/v1/"}
	}

	if c.Limiter.Default.MaxConcurrent <= 0 {
		c.Limiter.Default.MaxConcurrent = 2
	}
	if c.Limiter.Default.MaxQueue < 0 {
		c.Limiter.Default.MaxQueue = 0
	}
	if c.Limiter.Default.QueueTimeoutSec <= 0 {
		c.Limiter.Default.QueueTimeoutSec = 15
	}

	for i := range c.Limiter.Rules {
		r := &c.Limiter.Rules[i]
		if r.Name == "" {
			r.Name = fmt.Sprintf("rule-%d", i)
		}
		if r.Key == "" && r.KeyPrefix == "" {
			return fmt.Errorf("rule %q must specify key or key_prefix", r.Name)
		}
		if r.MaxConcurrent <= 0 {
			r.MaxConcurrent = c.Limiter.Default.MaxConcurrent
		}
		if r.MaxQueue < 0 {
			r.MaxQueue = 0
		}
		if r.QueueTimeoutSec <= 0 {
			r.QueueTimeoutSec = c.Limiter.Default.QueueTimeoutSec
		}
		if r.UserHeader != "" && r.UserMaxConcurrent <= 0 {
			r.UserMaxConcurrent = 2
		}
		if r.UserMaxQueue < 0 {
			r.UserMaxQueue = 0
		}
	}
	return nil
}
