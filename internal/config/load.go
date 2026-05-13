package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"gopkg.in/yaml.v3"
)

func DefaultSearchPaths() []string {
	paths := []string{}
	if env := os.Getenv("FORGELINK_CONFIG"); env != "" {
		paths = append(paths, env)
	}
	paths = append(paths, "./forgelink.yml")
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		paths = append(paths, filepath.Join(home, ".config", "forgelink", "forgelink.yml"))
	}
	paths = append(paths, "/etc/forgelink/forgelink.yml")
	return paths
}

func ResolvePath(explicit string) (string, error) {
	if explicit != "" {
		return explicit, nil
	}
	for _, candidate := range DefaultSearchPaths() {
		if _, err := os.Stat(candidate); err == nil {
			return candidate, nil
		}
	}
	return "", errors.New("no config file found; pass --config, set FORGELINK_CONFIG, or create ./forgelink.yml")
}

func Load(explicit string) (*Config, string, error) {
	path, err := ResolvePath(explicit)
	if err != nil {
		return nil, "", err
	}
	cfg, err := LoadFile(path)
	return nilIfErr(cfg, path, err)
}

func nilIfErr(cfg *Config, path string, err error) (*Config, string, error) {
	if err != nil {
		return nil, "", err
	}
	return cfg, path, nil
}

func LoadFile(path string) (*Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("open config %s: %w", path, err)
	}

	var cfg Config
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", path, err)
	}
	if err := rejectExplicitDestinationZeroDefaults(raw); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", path, err)
	}
	ApplyDefaults(&cfg)
	return &cfg, nil
}

func rejectExplicitDestinationZeroDefaults(raw []byte) error {
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return err
	}
	if len(doc.Content) == 0 {
		return nil
	}
	root := doc.Content[0]
	repos := mappingValue(root, "repositories")
	if repos == nil || repos.Kind != yaml.SequenceNode {
		return nil
	}
	fields := []string{"max_attempts", "timeout_seconds", "poll_interval_seconds", "poll_timeout_seconds"}
	for ri, repo := range repos.Content {
		rules := mappingValue(repo, "rules")
		if rules == nil || rules.Kind != yaml.SequenceNode {
			continue
		}
		for rj, rule := range rules.Content {
			destinations := mappingValue(rule, "destinations")
			if destinations == nil || destinations.Kind != yaml.SequenceNode {
				continue
			}
			for dk, dest := range destinations.Content {
				for _, field := range fields {
					node := mappingValue(dest, field)
					if node == nil || node.Kind != yaml.ScalarNode {
						continue
					}
					n, err := strconv.Atoi(node.Value)
					if err != nil {
						continue
					}
					if n < 1 {
						return fmt.Errorf("repositories[%d].rules[%d].destinations[%d].%s must be at least 1 when set", ri, rj, dk, field)
					}
				}
			}
		}
	}
	return nil
}

func mappingValue(node *yaml.Node, key string) *yaml.Node {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return node.Content[i+1]
		}
	}
	return nil
}

func ApplyDefaults(cfg *Config) {
	if cfg.Server.Listen == "" {
		cfg.Server.Listen = ":8080"
	}
	if cfg.Server.LogLevel == "" {
		cfg.Server.LogLevel = "info"
	}
	if cfg.Storage.RetentionDays == nil {
		cfg.Storage.RetentionDays = IntPtr(90)
	}
	if cfg.Security.MaxBodyBytes == 0 {
		cfg.Security.MaxBodyBytes = 2 << 20
	}
	if cfg.Security.RateLimitRPM == nil {
		cfg.Security.RateLimitRPM = IntPtr(120)
	}
	if cfg.Queue.WorkerConcurrency == 0 {
		cfg.Queue.WorkerConcurrency = 2
	}
	if cfg.Queue.WorkerMaxDeliverySeconds == 0 {
		cfg.Queue.WorkerMaxDeliverySeconds = 300
	}
	for ri := range cfg.Repositories {
		for rj := range cfg.Repositories[ri].Rules {
			if cfg.Repositories[ri].Rules[rj].PathsUnknownPolicy == "" {
				cfg.Repositories[ri].Rules[rj].PathsUnknownPolicy = "allow"
			}
			for dk := range cfg.Repositories[ri].Rules[rj].Destinations {
				dest := &cfg.Repositories[ri].Rules[rj].Destinations[dk]
				if dest.MaxAttempts == 0 {
					dest.MaxAttempts = 5
				}
				if dest.TimeoutSeconds == 0 {
					dest.TimeoutSeconds = 20
				}
				if dest.PollIntervalSecond == 0 {
					dest.PollIntervalSecond = 10
				}
				if dest.PollTimeoutSecond == 0 {
					dest.PollTimeoutSecond = 600
				}
			}
		}
	}
}
