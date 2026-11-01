package modelprovider

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGlobalCatalogStoresWriteOnlyCredentialsAndDefault(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "models.yaml")
	_ = os.WriteFile(path, []byte("revision: initial\nproviders: []\nprofiles: []\n"), 0600)
	manager, err := NewManager(path, Config{})
	if err != nil {
		t.Fatal(err)
	}
	view, _ := manager.View()
	profile := testConfig().Profiles[0]
	catalog := Catalog{Providers: []Provider{{ID: "test", Name: "Shared connection", Protocol: "openai_compatible", BaseURL: "https://example.com/v1"}}, Profiles: []Profile{profile}, DefaultProfile: "review", Credentials: map[string]string{"test": "write-only-api-key"}}
	saved, err := manager.SaveCatalog(catalog, view.ETag)
	if err != nil {
		t.Fatal(err)
	}
	if saved.DefaultProfile != "review" || !saved.Providers[0].CredentialConfigured {
		t.Fatal("default or credential not persisted")
	}
	raw, _ := json.Marshal(saved)
	if strings.Contains(string(raw), "write-only-api-key") {
		t.Fatal("credential leaked in response")
	}
	yamlBytes, _ := os.ReadFile(path)
	if strings.Contains(string(yamlBytes), "write-only-api-key") {
		t.Fatal("credential stored in YAML")
	}
	key := filepath.Join(dir, saved.Providers[0].SecretFile)
	value, err := os.ReadFile(key)
	if err != nil || string(value) != "write-only-api-key" {
		t.Fatal("credential not stored")
	}
	info, _ := os.Stat(key)
	if info.Mode().Perm() != 0600 {
		t.Fatal("credential file permissions unsafe")
	}
	// A different caller can resolve the default, or explicitly select another model.
	service, err := manager.Current()
	if err != nil {
		t.Fatal(err)
	}
	chosen, err := service.ResolveProfile("")
	if err != nil || chosen.ID != "review" {
		t.Fatal("global default could not be reused")
	}
	service.profiles["review"].client = mockClient(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"choices":[{"message":{"content":"shared response"},"finish_reason":"stop"}]}`))
	}))
	for _, consumer := range []string{"Summarize an audit report", "Assess supplied skill text"} {
		result, err := service.Generate(context.Background(), "", "Follow caller instructions", consumer)
		if err != nil || result.Text != "shared response" {
			t.Fatalf("generic model consumer failed: %v", err)
		}
	}
	// Updating model defaults without re-entering a key keeps the existing file.
	catalog.Credentials = nil
	catalog.Providers[0].SecretFile = ""
	second, err := manager.SaveCatalog(catalog, saved.ETag)
	if err != nil || second.Providers[0].SecretFile != saved.Providers[0].SecretFile {
		t.Fatalf("existing credential lost: %v", err)
	}
}
