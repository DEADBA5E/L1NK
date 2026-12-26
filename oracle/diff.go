package oracle

import (
	"fmt"
	"reflect"
	"strings"
)

type Difference struct {
	Detail string
	Key    string
}

type Known struct {
	Reason  string
	Request string
	Rows    func(want, got [][]any) bool
}

// ! Exceptions lists the differences from rekordbox that L1NK keeps on purpose, each with why.
var Exceptions = []Known{
	{
		Reason:  "rekordbox orders tracks with equal titles under an explicit sort with an unstable sort; L1NK keeps them in the order they were added",
		Request: "0x001004",
		Rows:    sameRowsOutOfOrder,
	},
	{
		Reason:  "rekordbox orders albums with equal names with an unstable sort",
		Request: "0x001003",
		Rows:    sameRowsOutOfOrder,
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

func sameRowsOutOfOrder(want, got [][]any) bool {
	if len(want) != len(got) {
		return false
	}
	count := map[string]int{}
	for _, r := range want {
		count[fmt.Sprint(r)]++
	}
	for _, r := range got {
		count[fmt.Sprint(r)]--
	}
	for _, n := range count {
		if n != 0 {
			return false
		}
	}
	for i := range want {
		if reflect.DeepEqual(want[i], got[i]) {
			continue
		}
		if fmt.Sprint(want[i][3]) != fmt.Sprint(got[i][3]) && !strings.EqualFold(fmt.Sprint(want[i][3]), fmt.Sprint(got[i][3])) {
			return false
		}
	}
	return true
}

func known(request string, want, got Record) (string, bool) {
	sameReplies := reflect.DeepEqual(want.Replies, got.Replies) && reflect.DeepEqual(want.Types, got.Types)
	for _, k := range Exceptions {
		if k.Request != request {
			continue
		}
		if k.Rows == nil {
			return k.Reason, true
		}
		if sameReplies && k.Rows(want.Items, got.Items) {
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
