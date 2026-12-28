package xara

import (
	"slices"
	"testing"
)

const sampleList = `coreaudio capture:
  AppleUSBAudioEngine:QRP Labs:QMX Transceiver:2110000:3  (QMX Transceiver)
  com.vbaudio.vbcable:B6E6D02E-CD32-4C95-B60B-2FC2621CA4E0  (VB-Cable, virtual)
coreaudio playback:
  AppleUSBAudioEngine:C-Media Electronics Inc.:USB PnP Sound Device:2112000:2,1  (USB PnP Sound Device)
  BuiltInSpeakerDevice  (Mac Studio Speakers)
`

func checkDevices(t *testing.T, got, want Devices) {
	t.Helper()
	if !slices.Equal(got.Capture, want.Capture) {
		t.Errorf("capture:\n got %q\nwant %q", got.Capture, want.Capture)
	}
	if !slices.Equal(got.Playback, want.Playback) {
		t.Errorf("playback:\n got %q\nwant %q", got.Playback, want.Playback)
	}
}

func TestParseDevices(t *testing.T) {
	checkDevices(t, ParseDevices(sampleList), Devices{
		Capture: []Device{
			{ID: qmxCapture, Name: "QMX Transceiver"},
			{ID: "com.vbaudio.vbcable:B6E6D02E-CD32-4C95-B60B-2FC2621CA4E0", Name: "VB-Cable, virtual"},
		},
		Playback: []Device{
			{ID: cmediaPlaying, Name: "USB PnP Sound Device"},
			{ID: "BuiltInSpeakerDevice", Name: "Mac Studio Speakers"},
		},
	})
}

func TestParseDevicesEmpty(t *testing.T) {
	for _, output := range []string{"", "coreaudio capture:\ncoreaudio playback:\n", "no sound system\n"} {
		checkDevices(t, ParseDevices(output), Devices{})
	}
}

func TestParseDevicesALSA(t *testing.T) {
	output := "alsa capture:\r\n  plughw:CARD=Device,DEV=0  (USB Audio Device)\r\n" +
		"alsa playback:\r\n  plughw:CARD=Device,DEV=0  (USB Audio Device)\r\n"
	one := []Device{{ID: "plughw:CARD=Device,DEV=0", Name: "USB Audio Device"}}
	checkDevices(t, ParseDevices(output), Devices{Capture: one, Playback: one})
}

// A name may hold brackets of its own, two devices may share a name, and lines
// that are not devices are passed over.
func TestParseDevicesOddLines(t *testing.T) {
	output := `  early:0  (Before any heading)
alsa capture:
warning: something (odd)
  no name here
  hw:1  (Speakers (USB Audio))
  hw:2  (Twin)
  hw:3  (Twin)
`
	checkDevices(t, ParseDevices(output), Devices{Capture: []Device{
		{ID: "hw:1", Name: "Speakers (USB Audio)"},
		{ID: "hw:2", Name: "Twin"},
		{ID: "hw:3", Name: "Twin"},
	}})
}
