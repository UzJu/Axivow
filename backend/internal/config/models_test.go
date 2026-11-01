package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/modelprovider"
)

func TestModelSecretsLoadRelativeAndNeverSerialize(t *testing.T) {
	dir := t.TempDir()
	secret := filepath.Join(dir, "key")
	if err := os.WriteFile(secret, []byte("top-secret"), 0600); err != nil {
		t.Fatal(err)
	}
	c := Config{Models: modelprovider.Config{Revision: "r1", Providers: []modelprovider.Provider{{ID: "test", Protocol: "anthropic", BaseURL: "https://example.com/v1", SecretFile: "key"}}}}
	if err := c.loadModels(filepath.Join(dir, "backend.yaml")); err != nil {
		t.Fatal(err)
	}
	if c.Models.Providers[0].Secret != "top-secret" {
		t.Fatal("secret not loaded")
	}
	raw, _ := json.Marshal(c.Models)
	if strings.Contains(string(raw), "top-secret") {
		t.Fatal("secret leaked")
	}
	c.Models.Providers[0].SecretFile = "missing"
	if c.loadModels(filepath.Join(dir, "backend.yaml")) == nil {
		t.Fatal("missing secret accepted")
	}
}
