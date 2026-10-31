package runtime

import (
	"fmt"

	"go.yaml.in/yaml/v3"
)

// policyFile is the documented RuntimePolicy YAML shape (apiVersion: axivow/v1).
type policyFile struct {
	APIVersion string `yaml:"apiVersion"`
	Kind       string `yaml:"kind"`
	Metadata   struct {
		Name string `yaml:"name"`
	} `yaml:"metadata"`
	Spec struct {
		Mode  string `yaml:"mode"`
		Rules []struct {
			ID       string `yaml:"id"`
			Priority int    `yaml:"priority"`
			When     struct {
				Event    string `yaml:"event"`
				Field    string `yaml:"field"`
				Detector string `yaml:"detector"`
			} `yaml:"when"`
			Then struct {
				Action string `yaml:"action"`
			} `yaml:"then"`
		} `yaml:"rules"`
	} `yaml:"spec"`
}

// ParsePolicyYAML parses the platform-published policy YAML into a local
// Policy. version is the platform revision identifier carried by the
// PolicySnapshot; it is not taken from the document.
func ParsePolicyYAML(data []byte, version string) (Policy, error) {
	var doc policyFile
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return Policy{}, err
	}
	if doc.APIVersion != "axivow/v1" {
		return Policy{}, fmt.Errorf("不支持的策略 apiVersion: %q", doc.APIVersion)
	}
	if doc.Kind != "" && doc.Kind != "RuntimePolicy" {
		return Policy{}, fmt.Errorf("不支持的策略 kind: %q", doc.Kind)
	}
	mode := Mode(doc.Spec.Mode)
	if mode != ModeObserve && mode != ModeBlock {
		return Policy{}, fmt.Errorf("无效策略模式: %q", doc.Spec.Mode)
	}
	p := Policy{Version: version, Mode: mode}
	for _, r := range doc.Spec.Rules {
		p.Rules = append(p.Rules, Rule{
			ID:       r.ID,
			Priority: r.Priority,
			Event:    r.When.Event,
			Field:    r.When.Field,
			Detector: r.When.Detector,
			Action:   Action(r.Then.Action),
		})
	}
	return p, nil
}

// DefaultObservePolicy is used when no verified platform policy has been
// received: it records nothing and never changes behavior.
func DefaultObservePolicy() Policy {
	return Policy{Version: "local-default", Mode: ModeObserve}
}
