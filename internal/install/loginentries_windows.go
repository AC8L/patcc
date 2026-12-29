package install

import (
	"errors"
	"fmt"

	"golang.org/x/sys/windows/registry"
)

// SystemLoginEntries is the registry of this Windows.
func SystemLoginEntries() LoginEntries { return registryEntries{} }

// registryEntries reaches a user's keys by SID under HKEY_USERS. They are there
// while that user is logged in.
type registryEntries struct{}

func (registryEntries) Entry(sid string) (command string, on bool, err error) {
	run, err := registry.OpenKey(registry.USERS, sid+runKey, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, registryError("open", sid+runKey, err)
	}
	defer run.Close()
	command, _, err = run.GetStringValue(entryName)
	if errors.Is(err, registry.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, registryError("read", sid+runKey, err)
	}

	approved, err := registry.OpenKey(registry.USERS, sid+approvedKey, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return command, true, nil
	}
	if err != nil {
		return "", false, registryError("open", sid+approvedKey, err)
	}
	defer approved.Close()
	mark, _, err := approved.GetBinaryValue(entryName)
	if err != nil && !errors.Is(err, registry.ErrNotExist) {
		return "", false, registryError("read", sid+approvedKey, err)
	}
	return command, !markedOff(mark), nil
}

func (registryEntries) SetEntry(sid, command string) error {
	// Only a user whose keys are loaded has this one, and a new user may lack
	// Run below it.
	user, err := registry.OpenKey(registry.USERS, sid, registry.CREATE_SUB_KEY)
	if errors.Is(err, registry.ErrNotExist) {
		return fmt.Errorf("the registry has nothing of the user %s now: that user has to be logged in", sid)
	}
	if err != nil {
		return registryError("open", sid, err)
	}
	defer user.Close()
	run, _, err := registry.CreateKey(user, runKey[1:], registry.SET_VALUE)
	if err != nil {
		return registryError("open", sid+runKey, err)
	}
	defer run.Close()
	if err := run.SetStringValue(entryName, command); err != nil {
		return registryError("write", sid+runKey, err)
	}
	return deleteValue(sid + approvedKey)
}

func (registryEntries) DeleteEntry(sid string) error { return deleteValue(sid + runKey) }

// deleteValue deletes patcc's value in a key. That there is none is no error.
func deleteValue(path string) error {
	key, err := registry.OpenKey(registry.USERS, path, registry.SET_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	if err != nil {
		return registryError("open", path, err)
	}
	defer key.Close()
	if err := key.DeleteValue(entryName); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return registryError("change", path, err)
	}
	return nil
}

func registryError(what, path string, err error) error {
	return fmt.Errorf(`cannot %s HKEY_USERS\%s in the registry: %w`, what, path, err)
}
