package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSaveLoadPermissions(t *testing.T) {
	p := filepath.Join(t.TempDir(), "sub", "config.toml")
	c, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	c.Upsert(Context{Name: "staging", Endpoint: "https://staging.example", Token: "zapx_test"})
	c.ActiveContext = "staging"
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v, want 0600", st.Mode().Perm())
	}
	c2, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if c2.ActiveContext != "staging" || c2.Get("staging").Token != "zapx_test" {
		t.Fatalf("roundtrip mismatch: %+v", c2)
	}
	if !c2.Delete("staging") || c2.ActiveContext != "" {
		t.Fatal("delete failed")
	}
}
