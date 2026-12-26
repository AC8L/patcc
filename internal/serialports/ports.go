// Package serialports lists the names of serial ports and compares them. No
// function here opens a device: listing reads folder entries (on Windows the
// registry), and opening a port could key a radio.
package serialports

import (
	"cmp"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
)

// Exists reports whether there is a serial port or file at path.
func Exists(path string) bool {
	if runtime.GOOS == "windows" {
		// os.Stat on Windows opens a device such as COM3, so ask the list.
		if name, ok := deviceName(path); ok {
			names, err := List()
			return err == nil && slices.ContainsFunc(names, func(n string) bool {
				return strings.EqualFold(n, name)
			})
		}
	}
	_, err := os.Stat(path)
	return err == nil
}

// Same reports whether a and b name the same port or file.
func Same(a, b string) bool {
	return resolve(a) == resolve(b)
}

func resolve(path string) string {
	if runtime.GOOS == "windows" {
		// Following links would open the device, as in Exists.
		if name, ok := deviceName(path); ok {
			return name
		}
	}
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	return filepath.Clean(path)
}

// deviceName returns the upper-case form of a Windows device name such as
// "COM3" or `\\.\COM12`, written with either slash. Windows takes a path whose
// last element is COMn, with or without an extension, to be that port, so such
// a path gives "COMn". Another path with folders in it is not a device name.
func deviceName(path string) (string, bool) {
	name := strings.ReplaceAll(path, "/", `\`)
	if rest, ok := strings.CutPrefix(name, `\\.\`); ok {
		name = rest
	} else {
		name = strings.TrimPrefix(name, `\\?\`)
	}
	name = strings.TrimRight(name, ": .")
	last := name[strings.LastIndexAny(name, `\:`)+1:]
	stem, _, _ := strings.Cut(last, ".")
	stem = strings.ToUpper(strings.TrimRight(stem, " "))
	if number, ok := strings.CutPrefix(stem, "COM"); ok && number != "" && strings.Trim(number, "0123456789") == "" {
		return stem, true
	}
	if name == "" || strings.Contains(name, `\`) {
		return "", false
	}
	return strings.ToUpper(name), true
}

// filterDarwin keeps the call-out devices among the names in /dev, without
// the ones that are not serial ports of a radio.
func filterDarwin(names []string) []string {
	var ports []string
	for _, n := range names {
		if strings.HasPrefix(n, "cu.") &&
			!strings.HasPrefix(n, "cu.Bluetooth") &&
			!strings.HasPrefix(n, "cu.debug") &&
			!strings.HasPrefix(n, "cu.wlan") {
			ports = append(ports, n)
		}
	}
	return ports
}

// listLinux lists the ports below root, which is "/" outside tests. The
// by-id names come first because they stay the same when a cable is moved.
func listLinux(root string) ([]string, error) {
	dev := filepath.Join(root, "dev")
	names, err := dirNames(dev)
	if err != nil {
		return nil, err
	}
	byID := filepath.Join(dev, "serial", "by-id")
	ids, err := dirNames(byID)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}

	var ports []string
	for _, n := range ids {
		ports = append(ports, filepath.Join(byID, n))
	}
	for _, prefix := range []string{"ttyUSB", "ttyACM", "ttyAMA"} {
		for _, n := range names {
			if strings.HasPrefix(n, prefix) {
				ports = append(ports, filepath.Join(dev, n))
			}
		}
	}
	for _, n := range names {
		if n == "serial0" || n == "serial1" {
			ports = append(ports, filepath.Join(dev, n))
		}
	}
	return ports, nil
}

// dirNames returns the names in a folder, sorted.
func dirNames(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.Name()
	}
	return names, nil
}

// sortCOM sorts port names by their number, so COM3 comes before COM10.
func sortCOM(names []string) {
	split := func(s string) (string, int) {
		prefix := strings.TrimRight(s, "0123456789")
		n, _ := strconv.Atoi(s[len(prefix):])
		return prefix, n
	}
	slices.SortFunc(names, func(a, b string) int {
		ap, an := split(a)
		bp, bn := split(b)
		return cmp.Or(cmp.Compare(ap, bp), cmp.Compare(an, bn))
	})
}
