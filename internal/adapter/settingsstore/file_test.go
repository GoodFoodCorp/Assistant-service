package settingsstore

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"goodfood/assistant-service/internal/application"
)

func TestFile_RoundTripPrivateAndClearable(t *testing.T) {
	f := NewFile(filepath.Join(t.TempDir(), "sub", "ai.json"))

	got, err := f.Load()
	require.NoError(t, err)
	assert.Nil(t, got, "nothing saved yet")

	in := application.AISettings{Provider: "anthropic", APIKey: "sk-ant-x", Model: "m", TimeoutSeconds: 30}
	require.NoError(t, f.Save(in))
	got, err = f.Load()
	require.NoError(t, err)
	assert.Equal(t, in, *got)

	info, err := os.Stat(f.path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm(), "the file holds a secret")

	require.NoError(t, f.Clear())
	require.NoError(t, f.Clear(), "clearing twice is fine")
	got, _ = f.Load()
	assert.Nil(t, got)
}

func TestFile_ErrorPaths(t *testing.T) {
	dir := t.TempDir()

	corrupt := NewFile(filepath.Join(dir, "corrupt.json"))
	require.NoError(t, os.WriteFile(corrupt.path, []byte("{nope"), 0o600))
	_, err := corrupt.Load()
	assert.Error(t, err, "a corrupt file is reported, not silently ignored")

	// A directory where the file should be: reading it fails with something other than "not exist".
	asDir := NewFile(filepath.Join(dir, "isdir"))
	require.NoError(t, os.Mkdir(asDir.path, 0o700))
	_, err = asDir.Load()
	assert.Error(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(asDir.path, "x"), []byte("x"), 0o600))
	assert.Error(t, asDir.Clear(), "removing a non-empty directory fails")

	// Parent is a regular file: MkdirAll fails.
	blocker := filepath.Join(dir, "blocker")
	require.NoError(t, os.WriteFile(blocker, []byte("x"), 0o600))
	assert.Error(t, NewFile(filepath.Join(blocker, "ai.json")).Save(application.AISettings{Provider: "demo"}))

	// Clearing a file that does not exist is not an error.
	assert.NoError(t, NewFile(filepath.Join(dir, "absent.json")).Clear())
}
