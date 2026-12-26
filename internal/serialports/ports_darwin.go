package serialports

import "path/filepath"

// List returns the serial ports of this machine.
func List() ([]string, error) {
	names, err := dirNames("/dev")
	if err != nil {
		return nil, err
	}
	ports := filterDarwin(names)
	for i, n := range ports {
		ports[i] = filepath.Join("/dev", n)
	}
	return ports, nil
}
