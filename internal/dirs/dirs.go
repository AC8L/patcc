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

// Moved are the folders that XDG_CONFIG_HOME and XDG_STATE_HOME have put in
// another place than patcc's usual one, each as the variable of patcc's own that
// says the same, "NAME=FOLDER". It is for a patcc that does not see them, such as
// one that systemd or launchd starts. Where PATCC_CONFIG_DIR or PATCC_STATE_DIR
// is set, the other variable moves nothing.
func Moved(getenv func(string) string) []string {
	var all []string
	// os.UserConfigDir reads XDG_CONFIG_HOME on neither of these.
	if runtime.GOOS != "darwin" && runtime.GOOS != "windows" &&
		getenv("PATCC_CONFIG_DIR") == "" && getenv("XDG_CONFIG_HOME") != "" {
		home, homeErr := os.UserHomeDir()
		if dir, err := Config(getenv); err == nil && (homeErr != nil || dir != filepath.Join(home, ".config", name)) {
			all = append(all, "PATCC_CONFIG_DIR="+dir)
		}
	}
	if getenv("PATCC_STATE_DIR") == "" && getenv("XDG_STATE_HOME") != "" {
		usual, usualErr := State(func(name string) string {
			if name == "XDG_STATE_HOME" {
				return ""
			}
			return getenv(name)
		})
		if dir, err := State(getenv); err == nil && (usualErr != nil || dir != usual) {
			all = append(all, "PATCC_STATE_DIR="+dir)
		}
	}
	return all
}
