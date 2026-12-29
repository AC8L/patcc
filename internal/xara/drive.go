package xara

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Limit is the drive a model starts at and the most it may be driven to, in dB.
// Only a radio listed here may be driven above 0, where xara clips the peaks:
// others must not be overdriven. The name is checked too, so that a Hamlib that
// gives the number to another radio does not get the higher drive.
func Limit(model int, modelIs string) (start string, most int) {
	if model == 2057 && strings.Contains(modelIs, "QMX") {
		return "4", 12
	}
	return "", 0
}

var drivePattern = regexp.MustCompile(`^-?[0-9]{1,2}(\.[0-9]{1,2})?$`)

// CheckDrive says why a drive may not be used. An empty drive leaves xara's own
// and is always allowed.
func CheckDrive(drive string, most int, knowsDriveMax bool) error {
	switch {
	case drive == "":
		return nil
	case !drivePattern.MatchString(drive):
		return fmt.Errorf("the drive %q is not a number of dB, such as -10, 4 or 2.5", drive)
	case !aboveZero(drive):
		return nil
	case most <= 0:
		return fmt.Errorf("the drive is %s dB, and this radio may not be driven above 0 dB", drive)
	}
	if value, _ := strconv.ParseFloat(drive, 64); value > float64(most) {
		return fmt.Errorf("the drive is %s dB, and this radio may be driven to at most %d dB", drive, most)
	}
	if !knowsDriveMax {
		return errors.New("a drive above 0 dB needs a xara that knows --drive-max-db, and the one in use does not")
	}
	return nil
}

// aboveZero compares the number, so that "-0" and "0.0" are not above 0. The
// drive has matched drivePattern, so it parses.
func aboveZero(drive string) bool {
	value, _ := strconv.ParseFloat(drive, 64)
	return value > 0
}
