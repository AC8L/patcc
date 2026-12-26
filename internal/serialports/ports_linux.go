package serialports

// List returns the serial ports of this machine.
func List() ([]string, error) {
	return listLinux("/")
}
