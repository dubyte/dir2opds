package main

import (
	"flag"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEnvNameForFlag(t *testing.T) {
	assert.Equal(t, "DIR2OPDS_PORT", envNameForFlag("port"))
	assert.Equal(t, "DIR2OPDS_PAGE_SIZE", envNameForFlag("page-size"))
	assert.Equal(t, "DIR2OPDS_HIDE_CALIBRE_FILES", envNameForFlag("hide-calibre-files"))
	assert.Equal(t, "DIR2OPDS_DIR", envNameForFlag("dir"))
}

type envTestFlags struct {
	port     *string
	debug    *bool
	pageSize *int
	dirs     multiFlag
}

func newEnvTestFlagSet() (*flag.FlagSet, *envTestFlags) {
	fs := flag.NewFlagSet("dir2opds", flag.ContinueOnError)
	f := &envTestFlags{}
	f.port = fs.String("port", "8080", "")
	f.debug = fs.Bool("debug", false, "")
	f.pageSize = fs.Int("page-size", 50, "")
	fs.Var(&f.dirs, "dir", "")
	return fs, f
}

func mapLookup(env map[string]string) func(string) (string, bool) {
	return func(name string) (string, bool) {
		value, ok := env[name]
		return value, ok
	}
}

func TestApplyEnvFlags(t *testing.T) {
	t.Run("sets flags from environment", func(t *testing.T) {
		fs, f := newEnvTestFlagSet()
		require.NoError(t, fs.Parse(nil))

		dirs := strings.Join([]string{"/srv/books", "comics=/srv/comics"}, string(filepath.ListSeparator))
		err := applyEnvFlags(fs, mapLookup(map[string]string{
			"DIR2OPDS_PORT":      "9090",
			"DIR2OPDS_DEBUG":     "true",
			"DIR2OPDS_PAGE_SIZE": "100",
			"DIR2OPDS_DIR":       dirs,
		}))
		require.NoError(t, err)

		assert.Equal(t, "9090", *f.port)
		assert.True(t, *f.debug)
		assert.Equal(t, 100, *f.pageSize)
		assert.Equal(t, []string{"/srv/books", "comics=/srv/comics"}, []string(f.dirs))
	})

	t.Run("command-line flags win over environment", func(t *testing.T) {
		fs, f := newEnvTestFlagSet()
		require.NoError(t, fs.Parse([]string{"-port", "7070", "-debug=false", "-dir", "/from/cli"}))

		err := applyEnvFlags(fs, mapLookup(map[string]string{
			"DIR2OPDS_PORT":      "9090",
			"DIR2OPDS_DEBUG":     "true",
			"DIR2OPDS_PAGE_SIZE": "100",
			"DIR2OPDS_DIR":       "/from/env",
		}))
		require.NoError(t, err)

		assert.Equal(t, "7070", *f.port)
		assert.False(t, *f.debug)
		assert.Equal(t, 100, *f.pageSize)
		assert.Equal(t, []string{"/from/cli"}, []string(f.dirs))
	})

	t.Run("invalid environment value names the variable", func(t *testing.T) {
		fs, _ := newEnvTestFlagSet()
		require.NoError(t, fs.Parse(nil))

		err := applyEnvFlags(fs, mapLookup(map[string]string{"DIR2OPDS_PAGE_SIZE": "many"}))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "DIR2OPDS_PAGE_SIZE")
	})

	t.Run("empty environment values are ignored", func(t *testing.T) {
		fs, f := newEnvTestFlagSet()
		require.NoError(t, fs.Parse(nil))

		err := applyEnvFlags(fs, mapLookup(map[string]string{"DIR2OPDS_PORT": "", "DIR2OPDS_DIR": ""}))
		require.NoError(t, err)
		assert.Equal(t, "8080", *f.port)
		assert.Empty(t, f.dirs)
	})

	t.Run("empty list entries are skipped", func(t *testing.T) {
		fs, f := newEnvTestFlagSet()
		require.NoError(t, fs.Parse(nil))

		value := string(filepath.ListSeparator) + "/srv/books" + string(filepath.ListSeparator)
		require.NoError(t, applyEnvFlags(fs, mapLookup(map[string]string{"DIR2OPDS_DIR": value})))
		assert.Equal(t, []string{"/srv/books"}, []string(f.dirs))
	})
}
