//go:build test

package v1_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	mgr "tounilab.com/vessel/manager/v1"
)

func TestAbsoluteConfigDecodeErrorDoesNotCarrySource(t *testing.T) {
	const secret = "private-value-543"
	path := filepath.Join(t.TempDir(), "database.toml")
	data := "[[entries]]\nname='app'\ntype='readwrite'\n[entries.postgres]\npassword='" + secret + "'\nport='invalid'\n"
	require.NoError(t, os.WriteFile(path, []byte(data), 0o600))
	_, err := mgr.LoadConfigForTest(path, nil)
	require.Error(t, err)
	require.False(t, leaks(err, secret), "decoder error retained the password line")
}

func TestConfigTypeErrorOmitsLiteralYAML(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	const secret = "pw-891"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "secret"), []byte(secret), 0o600))
	require.NoError(t, os.Symlink("secret", path))
	for _, opts := range [][]mgr.EnvOption{nil, {mgr.WithEnvVars(map[string]string{"NAME": "app"})}} {
		_, err := mgr.LoadConfigForTest(path, opts)
		require.Error(t, err)
		require.NotContains(t, err.Error(), secret)
	}
}

func TestConfigTypeErrorNamesTheExpectedType(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	const secret = "a into b"
	for data, want := range map[string]string{
		"entries:\n- postgres:\n    port: " + secret + "\n":        "line 3: invalid YAML value, want uint16",
		"entries:\n- '" + secret + "': a\n  '" + secret + "': b\n": "line 3: invalid YAML value",
	} {
		require.NoError(t, os.WriteFile(path, []byte(data), 0o600))
		_, err := mgr.LoadConfigForTest(path, nil)
		require.Error(t, err)
		require.True(t, strings.HasSuffix(err.Error(), want), err.Error())
		require.NotContains(t, err.Error(), secret)
	}
}
