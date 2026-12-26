//go:build test

package v1_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	mgr "tounilab.com/vessel/manager/v1"
)

// An absolute path is read wherever it is, as a config mounted in a container is. A relative
// one cannot climb out of the working directory, so neither can a name joined into it, and a
// file that is no config is refused before it is opened (#78).
func TestLoadConfigPaths(t *testing.T) {
	root := t.TempDir()
	work := filepath.Join(root, "service")
	outside, inside := filepath.Join(root, "database.yaml"), filepath.Join(work, "configs", "inside.yaml")
	env := filepath.Join(root, "local.env")
	if err := os.MkdirAll(filepath.Dir(inside), 0o700); err != nil {
		t.Fatal(err)
	}
	config := "entries:\n  - name: ${ENTRY}\n    type: readwrite\n    sqlite:\n      file_path: app.db\n"
	for path, text := range map[string]string{outside: config, inside: config, env: "ENTRY=primary\n"} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(work)

	const escapes, extension = "escapes working directory", "unsupported file extension"
	for path, refusal := range map[string]string{
		outside:                                  "",
		inside:                                   "",
		filepath.Join("configs", "inside.yaml"):  "",
		filepath.Join("..", "database.yaml"):     escapes,
		"configs/" + "../../database.yaml":       escapes,
		"configs/" + outside:                     "no such file",
		env:                                      extension,
		filepath.Join(root, "missing", "id_rsa"): extension,
		filepath.Join(root, "missing", "app.yml"): "no such file",
	} {
		cfg, err := mgr.LoadConfigForTest(path, []mgr.EnvOption{mgr.WithEnvFile(env)})
		if refusal != "" {
			if err == nil || !strings.Contains(err.Error(), refusal) {
				t.Errorf("%s: %v, want %q", path, err, refusal)
			}
			continue
		}
		if err != nil || len(cfg.Entries) != 1 || cfg.Entries[0].Name != "primary" {
			t.Errorf("%s: config = %+v, %v, want the entry named by the env file", path, cfg, err)
		}
	}
}
