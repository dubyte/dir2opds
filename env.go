package main

import (
	"flag"
	"fmt"
	"path/filepath"
	"strings"
)

const envPrefix = "DIR2OPDS_"

// envNameForFlag returns the DIR2OPDS_<FLAG> environment variable name for flag.
func envNameForFlag(name string) string {
	return envPrefix + strings.ToUpper(strings.ReplaceAll(name, "-", "_"))
}

// visitedFlagNames returns the names of flags explicitly set on fs.
func visitedFlagNames(fs *flag.FlagSet) map[string]bool {
	set := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	return set
}

// applyEnvFlags sets flags that were not passed on the command line from
// DIR2OPDS_<FLAG> environment variables. Command-line flags take precedence.
// Repeatable flags such as -dir accept an OS path-list separated value.
func applyEnvFlags(fs *flag.FlagSet, lookup func(string) (string, bool)) error {
	explicit := visitedFlagNames(fs)

	var firstErr error
	fs.VisitAll(func(f *flag.Flag) {
		if firstErr != nil || explicit[f.Name] {
			return
		}
		envName := envNameForFlag(f.Name)
		value, ok := lookup(envName)
		if !ok || value == "" {
			return
		}
		if _, ok := f.Value.(*multiFlag); ok {
			for _, part := range filepath.SplitList(value) {
				if part == "" {
					continue
				}
				if err := fs.Set(f.Name, part); err != nil {
					firstErr = fmt.Errorf("invalid %s: %w", envName, err)
					return
				}
			}
			return
		}
		if err := fs.Set(f.Name, value); err != nil {
			firstErr = fmt.Errorf("invalid %s: %w", envName, err)
		}
	})
	return firstErr
}

// resolveHideCalibre resolves the deprecated -calibre flag against
// -hide-calibre-files. Command-line flags take precedence over environment
// variables; within one source, hide-calibre-files wins. The second result
// reports whether the deprecated calibre value was used.
func resolveHideCalibre(cliSet, set map[string]bool, hideCalibreFiles, calibre bool) (value bool, usedDeprecated bool) {
	for _, source := range []map[string]bool{cliSet, set} {
		if source["hide-calibre-files"] {
			return hideCalibreFiles, false
		}
		if source["calibre"] {
			return calibre, true
		}
	}
	return hideCalibreFiles, false
}
