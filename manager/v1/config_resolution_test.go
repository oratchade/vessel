//go:build test

package v1_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	mgr "tounilab.com/vessel/manager/v1"
)

func TestConfigFollowsOnlyTheRequestedPath(t *testing.T) {
	root := t.TempDir()
	wd := filepath.Join(root, "service")
	require.NoError(t, os.MkdirAll(filepath.Join(wd, "real", "child"), 0o700))
	t.Chdir(wd)
	for path, name := range map[string]string{
		"../outside.yaml": "outside", "db.yaml": "wrong", "real/db.yaml": "chosen", "..data.yaml": "dots",
	} {
		require.NoError(t, os.WriteFile(path, []byte("entries: [{name: "+name+", type: readwrite, sqlite: {file_path: db}}]"), 0o600))
	}
	require.NoError(t, os.Symlink("../outside.yaml", "escape.yaml"))
	require.NoError(t, os.Symlink("real/child", "link"))
	_, err := mgr.LoadConfigForTest("escape.yaml", nil)
	if err == nil {
		t.Error("relative link loaded a config outside the working directory")
	}
	for path, want := range map[string]string{"link/../db.yaml": "chosen", wd + "/link/../db.yaml": "chosen", "..data.yaml": "dots"} {
		cfg, err := mgr.LoadConfigForTest(path, nil)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		if got := cfg.Entries[0].Name; got != want {
			t.Errorf("%s loaded %s, want %s", path, got, want)
		}
	}
}
