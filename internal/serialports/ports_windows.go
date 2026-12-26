package serialports

import (
	"errors"

	"golang.org/x/sys/windows/registry"
)

// List returns the serial ports of this machine.
func List() ([]string, error) {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, `HARDWARE\DEVICEMAP\SERIALCOMM`, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return nil, nil // the key is absent until a port has appeared
	}
	if err != nil {
		return nil, err
	}
	defer key.Close()

	values, err := key.ReadValueNames(0)
	if err != nil {
		return nil, err
	}
	var ports []string
	for _, v := range values {
		port, _, err := key.GetStringValue(v)
		if err != nil {
			return nil, err
		}
		ports = append(ports, port)
	}
	sortCOM(ports)
	return ports, nil
}
