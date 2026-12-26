//go:build test

package v1_test

import (
	"os"
	"path/filepath"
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
