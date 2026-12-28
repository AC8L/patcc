package patapi

import (
	"encoding/json"
	"net"
	"strings"
)

// VaraEntry is what patcc reads of one of Pat's sections for VARA.
type VaraEntry struct {
	Addr, Rig string
	Bandwidth int
	PTTCtrl   bool
}

// addrSections are the config sections whose "addr" may be a VARA modem's,
// sorted.
var addrSections = []string{"pactor_ptb", "varafm", "varahf"}

// section is the config's section called name, nil if it has none.
func (c Config) section(name string) map[string]any {
	section, _ := c[name].(map[string]any)
	return section
}

// Vara is the entry of the section "varahf" or "varafm". What the section lacks,
// or holds with another type, is zero.
func (c Config) Vara(section string) VaraEntry {
	fields := c.section(section)
	var e VaraEntry
	e.Addr, _ = fields["addr"].(string)
	e.Rig, _ = fields["rig"].(string)
	e.PTTCtrl, _ = fields["ptt_ctrl"].(bool)
	// Pat's answer gives a json.Number; a config made otherwise may not.
	switch n := fields["bandwidth"].(type) {
	case json.Number:
		i, _ := n.Int64()
		e.Bandwidth = int(i)
	case float64:
		e.Bandwidth = int(n)
	case int:
		e.Bandwidth = n
	}
	return e
}

// SetVara sets the address and the rig of that section, and makes the section if
// the config has none. An empty addr leaves the address as it is; an empty rig
// is set, and means no rig.
func (c Config) SetVara(section, addr, rig string) {
	fields := c.section(section)
	if fields == nil {
		fields = map[string]any{}
		c[section] = fields
	}
	if addr != "" {
		fields["addr"] = addr
	}
	fields["rig"] = rig
}

// MyCall is Pat's callsign.
func (c Config) MyCall() string {
	call, _ := c["mycall"].(string)
	return call
}

// SectionsAt are those of "varahf", "varafm" and "pactor_ptb" whose address is
// addr, sorted.
func (c Config) SectionsAt(addr string) []string {
	var at []string
	for _, name := range addrSections {
		if own, _ := c.section(name)["addr"].(string); own != "" && SameAddr(own, addr) {
			at = append(at, name)
		}
	}
	return at
}

// SameAddr reports whether a and b are the same host and port. localhost,
// 127.0.0.1 and ::1 are one host. What is no host and port equals only itself.
func SameAddr(a, b string) bool {
	hostA, portA, errA := net.SplitHostPort(a)
	hostB, portB, errB := net.SplitHostPort(b)
	if errA != nil || errB != nil {
		return a == b
	}
	return portA == portB && sameHost(hostA) == sameHost(hostB)
}

// sameHost writes the names of this computer in one way.
func sameHost(host string) string {
	switch host = strings.ToLower(host); host {
	case "127.0.0.1", "::1":
		return "localhost"
	}
	return host
}
