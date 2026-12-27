package patapi

import (
	"maps"
	"slices"
)

// Config is Pat's whole config as generic JSON, so that what patcc does not
// know goes back to Pat as it came.
type Config map[string]any

// Rig is one entry of the config's hamlib_rigs.
// The JSON names are those of patcc's API; in Pat's config the keys are those
// that Rig and SetRig use.
type Rig struct {
	Name    string `json:"name"`
	Network string `json:"network"`
	Address string `json:"address"`
	VFO     string `json:"vfo"`
}

// transports are the config sections whose "rig" names a rig, sorted.
var transports = []string{"ardop", "ax25", "pactor", "varafm", "varahf"}

func (c Config) rigs() map[string]any {
	rigs, _ := c["hamlib_rigs"].(map[string]any)
	return rigs
}

// Rigs are the rigs in the config, sorted by name.
func (c Config) Rigs() []Rig {
	var all []Rig
	for _, name := range slices.Sorted(maps.Keys(c.rigs())) {
		rig, _ := c.Rig(name)
		all = append(all, rig)
	}
	return all
}

// Rig is the rig called name.
func (c Config) Rig(name string) (Rig, bool) {
	entry, ok := c.rigs()[name]
	if !ok {
		return Rig{}, false
	}
	fields, _ := entry.(map[string]any)
	text := func(key string) string {
		s, _ := fields[key].(string)
		return s
	}
	return Rig{Name: name, Network: text("network"), Address: text("address"), VFO: text("VFO")}, true
}

// SetRig adds or replaces the rig called name, reached over TCP at address.
func (c Config) SetRig(name, address string) { c.SetRigVFO(name, address, "") }

// SetRigVFO is SetRig for a rig with that VFO: "A", "B", or "" for the one the
// radio is on.
func (c Config) SetRigVFO(name, address, vfo string) {
	rigs := c.rigs()
	if rigs == nil {
		rigs = map[string]any{}
		c["hamlib_rigs"] = rigs
	}
	rigs[name] = map[string]any{"network": "tcp", "address": address, "VFO": vfo}
}

// RemoveRig removes the rig called name and returns the transports that used
// it, which now have no rig.
func (c Config) RemoveRig(name string) (cleared []string) {
	cleared = c.TransportsUsing(name)
	c.point(cleared, "")
	delete(c.rigs(), name)
	return cleared
}

// RenameRig gives the rig old the name new and returns the transports that now
// name new. It changes nothing if either name is empty, if they are the same, or
// if new is another rig's name.
func (c Config) RenameRig(old, new string) (updated []string) {
	entry, have := c.rigs()[old]
	_, taken := c.rigs()[new]
	if old == "" || new == "" || old == new || taken {
		return nil
	}
	updated = c.TransportsUsing(old)
	c.point(updated, new)
	if have {
		c.rigs()[new] = entry
		delete(c.rigs(), old)
	}
	return updated
}

// TransportsUsing are the transports whose rig is name, sorted.
func (c Config) TransportsUsing(name string) []string {
	var using []string
	for _, transport := range transports {
		section, _ := c[transport].(map[string]any)
		if rig, ok := section["rig"].(string); ok && rig == name && name != "" {
			using = append(using, transport)
		}
	}
	return using
}

// point sets the rig of each of these transports, all of which have one.
func (c Config) point(sections []string, rig string) {
	for _, transport := range sections {
		c[transport].(map[string]any)["rig"] = rig
	}
}
