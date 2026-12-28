package patapi_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/AC8L/patcc/internal/patapi"
)

func TestVaraReadsEntry(t *testing.T) {
	want := patapi.VaraEntry{Addr: "localhost:8400", Rig: "QMX+", Bandwidth: 2300, PTTCtrl: true}
	// A bandwidth is a json.Number from Pat, and a float64 or an int where a
	// config is built by other means.
	for _, bandwidth := range []any{json.Number("2300"), float64(2300), 2300} {
		c := patapi.Config{"varafm": map[string]any{
			"addr": "localhost:8400", "rig": "QMX+", "bandwidth": bandwidth, "ptt_ctrl": true}}
		if got := c.Vara("varafm"); got != want {
			t.Errorf("bandwidth %T: %+v, want %+v", bandwidth, got, want)
		}
	}
	c := patapi.Config(decode(t, `{"varahf":{"addr":"localhost:8400","rig":"QMX+","bandwidth":2300,"ptt_ctrl":true}}`))
	if got := c.Vara("varahf"); got != want {
		t.Errorf("decoded: %+v, want %+v", got, want)
	}
}

func TestVaraMissingSection(t *testing.T) {
	for _, config := range []string{`{}`, `{"varafm":null}`, `{"varafm":"no section"}`,
		`{"varafm":{"addr":8400,"rig":true,"bandwidth":"wide","ptt_ctrl":"yes"}}`} {
		if got := patapi.Config(decode(t, config)).Vara("varafm"); got != (patapi.VaraEntry{}) {
			t.Errorf("%s: %+v, want the zero entry", config, got)
		}
	}
}

func TestSetVaraKeepsTheRest(t *testing.T) {
	c := patapi.Config(decode(t, `{"varahf":{"addr":"localhost:8300","rig":"","bandwidth":2300,"ptt_ctrl":true,"x":1.50}}`))
	c.SetVara("varahf", "127.0.0.1:8400", "QMX+")
	want := decode(t, `{"varahf":{"addr":"127.0.0.1:8400","rig":"QMX+","bandwidth":2300,"ptt_ctrl":true,"x":1.50}}`)
	if !reflect.DeepEqual(map[string]any(c), want) {
		t.Errorf("config is %v, want %v", c, want)
	}
}

func TestSetVaraNoRadio(t *testing.T) {
	c := patapi.Config(decode(t, `{"varahf":{"addr":"localhost:8300","rig":"QMX+"}}`))
	c.SetVara("varahf", "", "")
	if got, want := c.Vara("varahf"), (patapi.VaraEntry{Addr: "localhost:8300"}); got != want {
		t.Errorf("%+v, want %+v", got, want)
	}
}

func TestSetVaraMakesSection(t *testing.T) {
	for _, config := range []string{`{}`, `{"varafm":null}`} {
		c := patapi.Config(decode(t, config))
		c.SetVara("varafm", "127.0.0.1:8500", "QMX+")
		want := decode(t, `{"varafm":{"addr":"127.0.0.1:8500","rig":"QMX+"}}`)
		if !reflect.DeepEqual(map[string]any(c), want) {
			t.Errorf("%s became %v, want %v", config, c, want)
		}
	}
}

func TestMyCall(t *testing.T) {
	if got := patapi.Config(decode(t, cfg0)).MyCall(); got != "N0CALL" {
		t.Errorf("MyCall() = %q", got)
	}
	if got := (patapi.Config{}).MyCall(); got != "" {
		t.Errorf("MyCall() of an empty config = %q", got)
	}
}

func TestSameAddr(t *testing.T) {
	for _, pair := range [][2]string{
		{"localhost:8400", "127.0.0.1:8400"},
		{"127.0.0.1:8400", "[::1]:8400"},
		{"[::1]:8400", "localhost:8400"},
		{"shack:8400", "shack:8400"},
		{"no address", "no address"},
	} {
		if !patapi.SameAddr(pair[0], pair[1]) {
			t.Errorf("SameAddr(%q, %q) is false", pair[0], pair[1])
		}
	}
	for _, pair := range [][2]string{
		{"localhost:8400", "localhost:8500"},
		{"localhost:8400", "192.168.1.20:8400"},
		{"localhost", "127.0.0.1"},
		{"localhost:8400", "localhost"},
		{"no address", "another"},
	} {
		if patapi.SameAddr(pair[0], pair[1]) {
			t.Errorf("SameAddr(%q, %q) is true", pair[0], pair[1])
		}
	}
}

func TestSectionsAt(t *testing.T) {
	c := patapi.Config(decode(t, `{"varahf":{"addr":"localhost:8300"},"varafm":{"addr":"localhost:8300"},
	 "pactor_ptb":{"addr":"localhost:8300"},"ardop":{"addr":"localhost:8300"}}`))
	want := []string{"pactor_ptb", "varafm", "varahf"}
	if got := c.SectionsAt("127.0.0.1:8300"); !reflect.DeepEqual(got, want) {
		t.Errorf("SectionsAt = %q, want %q", got, want)
	}
	if got := c.SectionsAt("127.0.0.1:8400"); len(got) != 0 {
		t.Errorf("SectionsAt of an address nothing points at = %q", got)
	}
	// A section without an address points nowhere.
	if got := (patapi.Config{}).SectionsAt(""); len(got) != 0 {
		t.Errorf("SectionsAt(\"\") = %q", got)
	}
}
