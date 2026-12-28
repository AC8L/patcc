package xara

import (
	"strings"
	"testing"
)

func TestDriveCases(t *testing.T) {
	cases := []struct {
		drive string
		most  int
		knows bool
		want  string // part of the error; "" for no error
	}{
		{"", 0, false, ""},
		{"-10", 0, false, ""},
		{"0", 0, false, ""},
		{"0.0", 0, false, ""},
		{"-0", 0, false, ""},
		{"2.5", 12, true, ""},
		{"12", 12, true, ""},
		{"4", 0, true, "above 0"},
		{"0.5", 0, true, "above 0"},
		{"13", 12, true, "at most 12"},
		{"12.01", 12, true, "at most 12"},
		{"4", 12, false, "--drive-max-db"},
		{"abc", 12, true, "number of dB"},
		{"1e1", 12, true, "number of dB"},
		{"+4", 12, true, "number of dB"},
		{"100", 12, true, "number of dB"},
		{"4 ", 12, true, "number of dB"},
		{"1.234", 12, true, "number of dB"},
	}
	for _, c := range cases {
		err := CheckDrive(c.drive, c.most, c.knows)
		switch {
		case c.want == "" && err != nil:
			t.Errorf("CheckDrive(%q, %d, %v): %v", c.drive, c.most, c.knows, err)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("CheckDrive(%q, %d, %v) = %v, want an error with %q", c.drive, c.most, c.knows, err, c.want)
		}
	}
}

func TestLimit(t *testing.T) {
	cases := []struct {
		model   int
		modelIs string
		start   string
		most    int
	}{
		{2057, "QRPLabs QMX", "4", 12},
		{2057, "Other Thing", "", 0},
		{2050, "Lab599 TX-500", "", 0},
		{2050, "QRPLabs QMX", "", 0},
	}
	for _, c := range cases {
		if start, most := Limit(c.model, c.modelIs); start != c.start || most != c.most {
			t.Errorf("Limit(%d, %q) = %q, %d; want %q, %d", c.model, c.modelIs, start, most, c.start, c.most)
		}
	}
}
