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
	tests := []struct {
		flag string
		env  string
	}{
		{"port", "DIR2OPDS_PORT"},
		{"page-size", "DIR2OPDS_PAGE_SIZE"},
		{"hide-calibre-files", "DIR2OPDS_HIDE_CALIBRE_FILES"},
		{"dir", "DIR2OPDS_DIR"},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.env, envNameForFlag(tt.flag))
	}
}

func TestRealFlagSetWiring(t *testing.T) {
	seen := make(map[string]bool)
	dirIsMultiFlag := false
	flag.CommandLine.VisitAll(func(f *flag.Flag) {
		envName := envNameForFlag(f.Name)
		assert.False(t, seen[envName], "duplicate environment variable name %s", envName)
		seen[envName] = true
		if f.Name == "dir" {
			_, dirIsMultiFlag = f.Value.(*multiFlag)
		}
	})
	assert.NotEmpty(t, seen)
	assert.True(t, dirIsMultiFlag, "-dir must be a *multiFlag for env list splitting")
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

	t.Run("first invalid variable stops processing", func(t *testing.T) {
		fs, f := newEnvTestFlagSet()
		require.NoError(t, fs.Parse(nil))

		err := applyEnvFlags(fs, mapLookup(map[string]string{
			"DIR2OPDS_DEBUG": "not-a-bool",
			"DIR2OPDS_PORT":  "9090",
		}))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "DIR2OPDS_DEBUG")
		assert.Equal(t, "8080", *f.port)
	})

	t.Run("environment -dir values go through mount validation", func(t *testing.T) {
		root := t.TempDir()
		fs, f := newEnvTestFlagSet()
		require.NoError(t, fs.Parse(nil))

		require.NoError(t, applyEnvFlags(fs, mapLookup(map[string]string{"DIR2OPDS_DIR": "search=" + root})))
		_, err := buildMounts([]string(f.dirs))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "reserved")
	})
}

func TestCalibreEnvPrecedence(t *testing.T) {
	t.Run("cli calibre beats DIR2OPDS_HIDE_CALIBRE_FILES", func(t *testing.T) {
		fs := flag.NewFlagSet("test", flag.ContinueOnError)
		calibre := fs.Bool("calibre", true, "")
		hideCalibreFiles := fs.Bool("hide-calibre-files", true, "")
		require.NoError(t, fs.Parse([]string{"-calibre=false"}))
		cliSet := visitedFlagNames(fs)
		require.NoError(t, applyEnvFlags(fs, mapLookup(map[string]string{"DIR2OPDS_HIDE_CALIBRE_FILES": "true"})))
		allSet := visitedFlagNames(fs)

		value, deprecated := resolveHideCalibre(cliSet, allSet, *hideCalibreFiles, *calibre)
		assert.False(t, value)
		assert.True(t, deprecated)
	})

	tests := []struct {
		name       string
		cli        map[string]bool
		set        map[string]bool
		hide       bool
		calibre    bool
		want       bool
		deprecated bool
	}{
		{"defaults", nil, nil, true, false, true, false},
		{"cli hide beats env calibre", map[string]bool{"hide-calibre-files": true}, map[string]bool{"hide-calibre-files": true, "calibre": true}, false, true, false, false},
		{"env calibre used when cli unset", nil, map[string]bool{"calibre": true}, true, false, false, true},
		{"env hide beats env calibre", nil, map[string]bool{"hide-calibre-files": true, "calibre": true}, false, true, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			value, deprecated := resolveHideCalibre(tt.cli, tt.set, tt.hide, tt.calibre)
			assert.Equal(t, tt.want, value)
			assert.Equal(t, tt.deprecated, deprecated)
		})
	}
}
