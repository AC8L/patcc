package serialports

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func write(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestExistsAndSame(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("making a symlink needs extra rights on Windows")
	}
	dir := t.TempDir()
	f := filepath.Join(dir, "f")
	l := filepath.Join(dir, "l")
	other := filepath.Join(dir, "other")
	write(t, f)
	write(t, other)
	if err := os.Symlink(f, l); err != nil {
		t.Fatal(err)
	}

	if !Exists(f) || !Exists(l) {
		t.Errorf("Exists(f) = %v, Exists(l) = %v, want both true", Exists(f), Exists(l))
	}
	if !Same(f, l) {
		t.Error("Same(f, l) = false, want true")
	}
	if Same(f, other) {
		t.Error("Same(f, other) = true, want false")
	}
	if err := os.Remove(f); err != nil {
		t.Fatal(err)
	}
	if Exists(f) || Exists(l) {
		t.Errorf("after removal Exists(f) = %v, Exists(l) = %v, want both false", Exists(f), Exists(l))
	}
}

// Names that do not exist cannot be resolved, so they are compared as cleaned paths.
func TestSameMissing(t *testing.T) {
	a := filepath.Join(t.TempDir(), "gone")
	if !Same(a, a+string(filepath.Separator)+".") {
		t.Error("Same of two spellings of a missing path = false, want true")
	}
	if Same(a, a+"2") {
		t.Error("Same of two missing paths = true, want false")
	}
}

func TestDeviceName(t *testing.T) {
	for in, want := range map[string]string{
		"COM3":             "COM3",
		"com3":             "COM3",
		"COM10:":           "COM10",
		`\\.\COM12`:        "COM12",
		"//./COM3":         "COM3",
		`\\?\COM3`:         "COM3",
		"//?/com3":         "COM3",
		`C:\x\COM3`:        "COM3",
		"C:/x/com3":        "COM3",
		`C:\x\Com3.txt`:    "COM3",
		`C:\x\COM3 . `:     "COM3",
		`C:\x\COM3 .log`:   "COM3",
		"C:COM3":           "COM3",
		"com3.txt":         "COM3",
		`C:\x\COM`:         "",
		`C:\x\COM3a`:       "",
		`C:\COM3\f`:        "",
		`C:\temp\f`:        "",
		"/dev/cu.usbmodem": "",
		"":                 "",
	} {
		got, ok := deviceName(in)
		if got != want || ok != (want != "") {
			t.Errorf("deviceName(%q) = %q, %v, want %q", in, got, ok, want)
		}
	}
}

// Without the guard for device names, these would reach os.Stat or
// filepath.EvalSymlinks, which can open a port.
func TestWindowsDeviceNames(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("device names such as COM3 exist only on Windows")
	}
	for _, other := range []string{`\\.\COM3`, "//./COM3", `\\?\COM3`, `C:\x\COM3`} {
		if !Same("com3", other) {
			t.Errorf("Same(com3, %q) = false, want true", other)
		}
	}
	if Exists("COM250") {
		t.Error("Exists(COM250) = true, want false")
	}
}

func TestList(t *testing.T) {
	// Reads names only; what is plugged in differs between machines.
	if _, err := List(); err != nil {
		t.Fatal(err)
	}
}

func TestFilterDarwin(t *testing.T) {
	got := filterDarwin([]string{
		"cu.usbmodem1", "cu.Bluetooth-Incoming-Port", "cu.debug-console", "cu.wlan-debug", "tty.usbmodem1",
	})
	if want := []string{"cu.usbmodem1"}; !slices.Equal(got, want) {
		t.Errorf("filterDarwin = %q, want %q", got, want)
	}
}

func TestListFromLinuxTree(t *testing.T) {
	root := t.TempDir()
	at := func(name string) string { return filepath.Join(root, "dev", filepath.FromSlash(name)) }
	for _, name := range []string{
		"serial1", "serial0", "ttyAMA0", "ttyACM0", "ttyUSB0", "ttyS0", "null",
		"serial/by-id/usb-Example_B", "serial/by-id/usb-Example_A",
	} {
		write(t, at(name))
	}
	got, err := listLinux(root)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		at("serial/by-id/usb-Example_A"), at("serial/by-id/usb-Example_B"),
		at("ttyUSB0"), at("ttyACM0"), at("ttyAMA0"), at("serial0"), at("serial1"),
	}
	if !slices.Equal(got, want) {
		t.Errorf("listLinux = %q, want %q", got, want)
	}
}

func TestListFromLinuxTreeWithoutByID(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "dev", "ttyUSB0"))
	got, err := listLinux(root)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{filepath.Join(root, "dev", "ttyUSB0")}; !slices.Equal(got, want) {
		t.Errorf("listLinux = %q, want %q", got, want)
	}
}

func TestSortCOM(t *testing.T) {
	got := []string{"COM10", "COM3"}
	sortCOM(got)
	if want := []string{"COM3", "COM10"}; !slices.Equal(got, want) {
		t.Errorf("sortCOM = %q, want %q", got, want)
	}
}
