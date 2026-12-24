package library

import (
	"strconv"
	"strings"
)

var camelotWheel = [12][2][]string{
	{{"abm", "g#m"}, {"b", "cb"}},
	{{"ebm", "d#m"}, {"f#", "gb"}},
	{{"bbm", "a#m"}, {"db", "c#"}},
	{{"fm", "e#m"}, {"ab", "g#"}},
	{{"cm", "b#m"}, {"eb", "d#"}},
	{{"gm"}, {"bb", "a#"}},
	{{"dm"}, {"f", "e#"}},
	{{"am"}, {"c", "b#"}},
	{{"em", "fbm"}, {"g"}},
	{{"bm", "cbm"}, {"d"}},
	{{"f#m", "gbm"}, {"a"}},
	{{"c#m", "dbm"}, {"e", "fb"}},
}

var keyCodes = func() map[string]uint32 {
	codes := map[string]uint32{}
	for i, pair := range camelotWheel {
		for mode, names := range pair {
			for _, n := range names {
				codes[n] = uint32(2*i + mode + 1)
			}
		}
	}
	return codes
}()

func KeyCode(name string) uint32 {
	return keyCodes[strings.ToLower(strings.TrimSpace(name))]
}

// ! CamelotName is the key name players show for a Camelot value such as 8A, or empty when it isn't one.
func CamelotName(camelot string) string {
	number, mode := strings.CutSuffix(camelot, "A")
	step := 1
	if !mode {
		if number, mode = strings.CutSuffix(camelot, "B"); !mode {
			return ""
		}
		step = 2
	}
	n, err := strconv.Atoi(number)
	if err != nil || n < 1 || n > 12 {
		return ""
	}
	return keyNames[2*(n-1)+step]
}
