package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// appImage is the AppImage that this patcc runs from.
type appImage struct {
	File    string // the full path of the .AppImage itself, never one in its mount
	Mounted bool   // false when it was unpacked to run
}

// ownAppImage says whether patcc's program lies inside an AppImage. The error
// says that it does, or may, but that the file is not there any more or cannot be
// told.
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
	program, err := resolvedPath(exe)
	if err != nil {
		return appImage{}, false, nil
	}
	// The runtime makes APPDIR from TMPDIR as that was given, so both paths may
	// be relative. They are from the working folder: the runtime starts patcc in
	// the one that it was started in itself, and patcc never leaves it.
	const noFolder = "the folder that patcc was started in is not there any more: %w"
	folder, err := resolvedPath(dir)
	if err != nil { // the program may be one in a mount
		return appImage{}, true, fmt.Errorf(noFolder, err)
	}
	rel, err := filepath.Rel(folder, program)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return appImage{}, false, nil
	}
	if file, err = filepath.Abs(file); err != nil {
		return appImage{}, true, fmt.Errorf(noFolder, err)
	}
	// The runtime names the folder where it mounts an AppImage .mount_ and
	// more. OWD does not tell: it can come from another AppImage.
	image = appImage{File: file, Mounted: strings.HasPrefix(filepath.Base(dir), ".mount_")}
	info, err := os.Stat(file)
	if err == nil && !info.Mode().IsRegular() {
		err = fmt.Errorf("%s is no file", file)
	}
	if err != nil {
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

// resolvedPath is the full path of path, with its links resolved as far as it is
// there; the rest stays as it is. Another run of the same unpacked AppImage removes the folder
// that they share when it ends, and the folder for temporary files may be a link.
// It fails only for a relative path when the working folder is gone.
func resolvedPath(path string) (string, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	for there := path; ; {
		if resolved, err := filepath.EvalSymlinks(there); err == nil {
			return filepath.Join(resolved, path[len(there):]), nil
		}
		above := filepath.Dir(there)
		if above == there {
			return path, nil
		}
		there = above
	}
}
