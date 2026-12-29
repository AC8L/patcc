package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// appImage is the AppImage that this patcc runs from.
type appImage struct {
	File    string // the .AppImage itself, never a path in its mount
	Mounted bool   // false when it was unpacked to run
}

// ownAppImage says whether patcc's program lies inside an AppImage. The error
// says that it does, but that the file is not there any more.
func ownAppImage() (image appImage, inside bool, err error) {
	if goos != "linux" {
		return appImage{}, false, nil
	}
	environment := environ()
	file, dir := variable(environment, "APPIMAGE"), variable(environment, "APPDIR")
	if file == "" || dir == "" {
		return appImage{}, false, nil
	}
	// A terminal or an editor that is an AppImage hands its variables to all
	// that is started in it, so they count only if patcc lies below APPDIR.
	exe, err := executable()
	if err != nil {
		return appImage{}, false, nil
	}
	rel, err := filepath.Rel(resolvedPath(dir), resolvedPath(exe))
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return appImage{}, false, nil
	}
	// The runtime names the folder where it mounts an AppImage .mount_ and
	// more. OWD does not tell: it can come from another AppImage.
	image = appImage{File: file, Mounted: strings.HasPrefix(filepath.Base(dir), ".mount_")}
	if _, err := os.Stat(file); err != nil {
		return image, true, fmt.Errorf("the AppImage that patcc runs from is not there any more: %w", err)
	}
	return image, true, nil
}

// variable is the value of a variable in an environment, or "".
func variable(environment []string, name string) string {
	for _, v := range environment {
		if value, ok := strings.CutPrefix(v, name+"="); ok {
			return value
		}
	}
	return ""
}

// resolvedPath is path with its links resolved as far as it is there; the rest
// stays as it is. Another run of the same unpacked AppImage removes the folder
// that they share when it ends, and the folder for temporary files may be a link.
func resolvedPath(path string) string {
	path = filepath.Clean(path)
	for there := path; ; {
		if resolved, err := filepath.EvalSymlinks(there); err == nil {
			return filepath.Join(resolved, path[len(there):])
		}
		above := filepath.Dir(there)
		if above == there {
			return path
		}
		there = above
	}
}
