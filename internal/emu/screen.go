package emu

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
)

type Text struct {
	Text string `json:"text"`
	X    int    `json:"x"`
	Y    int    `json:"y"`
}

// ! Screen is the text on a deck's screen, from top to bottom.
type Screen []Text

func (s Screen) sorted() Screen {
	slices.SortFunc(s, func(a, b Text) int { return cmp.Or(cmp.Compare(a.Y, b.Y), cmp.Compare(a.X, b.X)) })
	return s
}

func (s Screen) in(a area) Screen {
	return slices.DeleteFunc(slices.Clone(s), func(t Text) bool {
		return t.X < a.left || t.X >= a.right || t.Y < a.top || t.Y >= a.bottom
	})
}

var lookalikes = strings.NewReplacer(" ", "", "1", "I", "L", "I", "А", "A", "В", "B", "Е", "E", "К", "K", "М", "M", "О", "O", "Р", "P", "С", "C", "Т", "T")

func blur(s string) string { return lookalikes.Replace(strings.ToUpper(s)) }

// ! holds reports whether text has the label in it, but not as the end of an abbreviated one, as O.ARTIST has ARTIST.
func holds(text, label string) bool {
	before, _, ok := strings.Cut(text, label)
	return ok && !strings.HasSuffix(before, ".")
}

// ! find prefers text that is the label to text that only holds it, as an icon beside the label may be read as a letter,
// ! and that to text that looks like it, however it is spaced.
func (s Screen) find(label string) (Text, bool) {
	for _, match := range []func(string) bool{
		func(text string) bool { return strings.EqualFold(text, label) },
		func(text string) bool { return holds(strings.ToUpper(text), strings.ToUpper(label)) },
		func(text string) bool { return holds(blur(text), blur(label)) },
	} {
		if i := slices.IndexFunc(s, func(t Text) bool { return match(t.Text) }); i >= 0 {
			return s[i], true
		}
	}
	return Text{}, false
}

func (s Screen) Has(label string) bool {
	_, ok := s.find(label)
	return ok
}

func (s Screen) Matches(re *regexp.Regexp) []string {
	var out []string
	for _, t := range s {
		if m := re.FindString(t.Text); m != "" {
			out = append(out, m)
		}
	}
	return out
}

func (s Screen) String() string {
	texts := make([]string, len(s))
	for i, t := range s {
		texts[i] = t.Text
	}
	return strings.Join(texts, " | ")
}
