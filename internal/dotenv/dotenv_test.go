package dotenv

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSetAndLoad(t *testing.T) {
	p := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(p, []byte("# note\nA=old\nB=\"b=1\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{"A": "new", "C": "c"} {
		if err := Set(p, k, v); err != nil {
			t.Fatal(err)
		}
	}
	m, err := Load(p)
	if err != nil || len(m) != 3 || m["A"] != "new" || m["B"] != "b=1" || m["C"] != "c" {
		t.Errorf("got %v, %v", m, err)
	}
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode())
	}
}
