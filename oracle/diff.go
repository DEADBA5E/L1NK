package oracle

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
)

type Difference struct {
	Detail string
	Key    string
}

type Known struct {
	Reason  string
	Request string
	Rows    func(want, got Record) bool
}

// ! Exceptions lists the differences from rekordbox that L1NK keeps on purpose, each with why. One without a Request
// ! is for every request.
var Exceptions = []Known{
	{
		Reason: "rekordbox orders albums with the same name, and tracks with the same title under an explicit sort or from every artist or album, with an unstable sort",
		Rows:   sameRowsOutOfOrder,
	},
	{
		Reason:  "rekordbox leaves the key and BPM of the row it sent before in the row with a track's file type",
		Request: "0x002102",
		Rows:    sameButLeftovers,
	},
	{
		Reason:  "rekordbox answers user info with a 160-byte record of its own; CDJs accept the plain acknowledgement L1NK sends",
		Request: "0x003006",
	},
	{
		Reason:  "rekordbox lists only the history of the LINK session it is recording; L1NK records none, so it lists them all",
		Request: "0x001012",
	},
}

const (
	every         = float64(0xffffffff)
	itemAlbum     = 2
	itemFlags     = 10
	itemKind      = 6
	itemName      = 3
	itemSortedArg = 1
)

func unstable(r Record, item []any) bool {
	if len(item) > itemKind && item[itemKind] == float64(itemAlbum) {
		return true
	}
	return slices.Contains(r.Args, any(every)) || len(r.Args) > itemSortedArg && r.Args[itemSortedArg] != 0.0
}

func sameRowsOutOfOrder(want, got Record) bool {
	if len(want.Items) != len(got.Items) {
		return false
	}
	count := map[string]int{}
	for i, w := range want.Items {
		g := got.Items[i]
		count[fmt.Sprint(w)]++
		count[fmt.Sprint(g)]--
		if !reflect.DeepEqual(w, g) && (!unstable(want, w) || !strings.EqualFold(fmt.Sprint(w[itemName]), fmt.Sprint(g[itemName]))) {
			return false
		}
	}
	for _, n := range count {
		if n != 0 {
			return false
		}
	}
	return true
}

func sameButLeftovers(want, got Record) bool {
	return len(want.Items) == len(got.Items) && len(want.Items) > 0 && len(want.Items[0]) > itemFlags &&
		reflect.DeepEqual(want.Items[0][:itemFlags], got.Items[0][:itemFlags]) && reflect.DeepEqual(want.Items[1:], got.Items[1:])
}

func known(request string, want, got Record) (string, bool) {
	sameReplies := reflect.DeepEqual(want.Replies, got.Replies) && reflect.DeepEqual(want.Types, got.Types)
	for _, k := range Exceptions {
		if k.Request != "" && k.Request != request {
			continue
		}
		if k.Rows == nil {
			return k.Reason, true
		}
		if sameReplies && k.Rows(want, got) {
			return k.Reason, true
		}
	}
	return "", false
}

func row(r []any) string {
	parts := make([]string, len(r))
	for i, v := range r {
		s := fmt.Sprint(v)
		if len(s) > 40 {
			s = s[:40]
		}
		parts[i] = s
	}
	return "[" + strings.Join(parts, " ") + "]"
}

// ! Diff compares a probe of L1NK with a probe of rekordbox, request by request and field
// ! by field, and returns every difference not listed in Exceptions.
func Diff(want, got []Record) (diffs []Difference, excused []Difference) {
	byKey := map[string]Record{}
	for _, r := range got {
		byKey[r.Key()] = r
	}
	for _, w := range want {
		g, ok := byKey[w.Key()]
		if !ok {
			diffs = append(diffs, Difference{Detail: "not requested from L1NK", Key: w.Key()})
			continue
		}
		var details []string
		if len(w.Items) != len(g.Items) {
			details = append(details, fmt.Sprintf("%d rows, want %d", len(g.Items), len(w.Items)))
		}
		for i := range min(len(w.Items), len(g.Items)) {
			if !reflect.DeepEqual(w.Items[i], g.Items[i]) {
				details = append(details, fmt.Sprintf("row %d is %s, want %s", i, row(g.Items[i]), row(w.Items[i])))
				break
			}
		}
		if !reflect.DeepEqual(w.Replies, g.Replies) || !reflect.DeepEqual(w.Types, g.Types) {
			details = append(details, fmt.Sprintf("replies %v %v, want %v %v", g.Types, g.Replies, w.Types, w.Replies))
		}
		if len(details) == 0 {
			continue
		}
		d := Difference{Detail: strings.Join(details, "; "), Key: w.Key()}
		if reason, ok := known(w.Request, w, g); ok {
			d.Detail = reason
			excused = append(excused, d)
			continue
		}
		diffs = append(diffs, d)
	}
	return diffs, excused
}
