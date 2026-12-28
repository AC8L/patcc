package hamlib

import (
	"cmp"
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Model is one radio model Hamlib knows.
type Model struct {
	ID                int
	Mfg, Name, Status string
}

// mfgWidth is the width of the maker's column in `rigctl -l`.
const mfgWidth = 23

var (
	// The model number, then the other columns.
	modelLine = regexp.MustCompile(`^\s*(\d+)\s\s(.*)$`)
	// Name, version, status and macro, read from the right so that a name
	// filling its column does not run into the version.
	modelColumns = regexp.MustCompile(`^(.*\S)\s+\S+\s+(Alpha|Untested|Beta|Stable|Buggy)(?:\s+RIG_\S*)?\s*$`)
	columnGap    = regexp.MustCompile(`\s{2,}`)
)

// ParseModels reads the output of `rigctl -l`. The models are sorted by maker
// and name, and each number appears once.
func ParseModels(out []byte) []Model {
	models := []Model{}
	seen := map[int]bool{}
	for line := range strings.SplitSeq(string(out), "\n") {
		m, ok := parseModel(line)
		if ok && !seen[m.ID] {
			seen[m.ID] = true
			models = append(models, m)
		}
	}
	SortModels(models)
	return models
}

// SortModels sorts models by maker and name, the order in which they are
// listed.
func SortModels(models []Model) {
	slices.SortFunc(models, func(a, b Model) int {
		return cmp.Or(strings.Compare(a.Mfg, b.Mfg), strings.Compare(a.Name, b.Name), cmp.Compare(a.ID, b.ID))
	})
}

func parseModel(line string) (Model, bool) {
	match := modelLine.FindStringSubmatch(line)
	if match == nil {
		return Model{}, false
	}
	id, err := strconv.Atoi(match[1])
	if err != nil {
		return Model{}, false
	}
	mfg, rest, ok := cutMfg(match[2])
	if !ok {
		return Model{}, false
	}
	columns := modelColumns.FindStringSubmatch(rest)
	if columns == nil {
		return Model{}, false
	}
	return Model{ID: id, Mfg: mfg, Name: columns[1], Status: columns[2]}, true
}

// cutMfg splits the maker off the columns that follow it. A maker that fills
// its column is followed by one space only, so the column's width decides
// before the gap between columns does.
func cutMfg(s string) (mfg, rest string, ok bool) {
	if len(s) > mfgWidth && s[mfgWidth-1] == ' ' && s[mfgWidth] != ' ' {
		return strings.TrimSpace(s[:mfgWidth]), s[mfgWidth:], true
	}
	parts := columnGap.Split(s, 2)
	if len(parts) != 2 {
		return "", "", false
	}
	return parts[0], parts[1], true
}

// IsTest reports whether m is one of Hamlib's own stand-ins, such as Dummy,
// and not a radio.
func IsTest(m Model) bool { return m.Mfg == "Hamlib" }

const listTimeout = 30 * time.Second

// Models lists the models this installation knows.
func (i Install) Models(ctx context.Context) ([]Model, error) {
	ctx, cancel := context.WithTimeout(ctx, listTimeout)
	defer cancel()
	out, errOut, err := run(ctx, i.Rigctl, "-l")
	if err != nil {
		return nil, err
	}
	// Some Hamlib versions write part of the list to stderr.
	return ParseModels(slices.Concat(out, []byte("\n"), errOut)), nil
}
