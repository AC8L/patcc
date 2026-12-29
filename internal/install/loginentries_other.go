//go:build !windows

package install

// SystemLoginEntries is the registry of Windows. This system has none.
func SystemLoginEntries() LoginEntries { return nil }
