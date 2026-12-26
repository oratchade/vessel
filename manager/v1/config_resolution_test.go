//go:build test

package v1_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	mgr "tounilab.com/vessel/manager/v1"
)

// A link is followed wherever it leads: whoever can create one there can write the config.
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
	require.NoError(t, os.Symlink("../outside.yaml", "shared.yaml"))
	require.NoError(t, os.Symlink(filepath.Join(wd, "db.yaml"), "absolute.yaml"))
	require.NoError(t, os.Symlink("real/child", "link"))
	for _, path := range []string{"../outside.yaml", "real/../../outside.yaml"} {
		if _, err := mgr.LoadConfigForTest(path, nil); err == nil {
			t.Errorf("%s loaded a config outside the working directory", path)
		}
	}
	for path, want := range map[string]string{
		"link/../db.yaml": "chosen", wd + "/link/../db.yaml": "chosen", "..data.yaml": "dots",
		"shared.yaml": "outside", "absolute.yaml": "wrong", "../service/db.yaml": "wrong",
	} {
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
