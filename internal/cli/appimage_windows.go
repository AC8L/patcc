package cli

// keepOpenFiles does nothing: there is no AppImage on Windows.
func keepOpenFiles() error {
	return nil
}
