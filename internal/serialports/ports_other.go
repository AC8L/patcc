//go:build !darwin && !linux && !windows

package serialports

// List returns nothing: patcc does not know the port names of this system.
func List() ([]string, error) {
	return nil, nil
}
