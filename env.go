package main

import (
	"flag"
	"fmt"
	"path/filepath"
	"strings"
)

const envPrefix = "DIR2OPDS_"

func envNameForFlag(name string) string {
	return envPrefix + strings.ToUpper(strings.ReplaceAll(name, "-", "_"))
}

// applyEnvFlags sets flags that were not passed on the command line from
// DIR2OPDS_<FLAG> environment variables. Command-line flags take precedence.
// Repeatable flags such as -dir accept an OS path-list separated value.
func applyEnvFlags(fs *flag.FlagSet, lookup func(string) (string, bool)) error {
	explicit := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) { explicit[f.Name] = true })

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
