// Package dirs says which folders patcc keeps its files in.
package dirs

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
)

const name = "patcc"

// Config returns the folder of patcc's stored file. It does not create it.
func Config(getenv func(string) string) (string, error) {
	if dir := getenv("PATCC_CONFIG_DIR"); dir != "" {
		return dir, nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, name), nil
}

// State returns the folder of patcc's log and other state. It does not create
// it.
func State(getenv func(string) string) (string, error) {
	if dir := getenv("PATCC_STATE_DIR"); dir != "" {
		return dir, nil
	}
	if base := getenv("XDG_STATE_HOME"); base != "" {
		return filepath.Join(base, name), nil
	}
	if runtime.GOOS == "windows" {
		base := getenv("LocalAppData")
		if base == "" {
			return "", errors.New("%LocalAppData% is not set")
		}
		return filepath.Join(base, name), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if runtime.GOOS == "darwin" {
		return filepath.Join(home, "Library", "Application Support", name), nil
	}
	return filepath.Join(home, ".local", "state", name), nil
}
