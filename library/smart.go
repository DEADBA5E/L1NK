package library

import (
	"cmp"
	"encoding/xml"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/DEADBA5E/L1NK/masterdb"
	"github.com/cockroachdb/errors"
)

type smartCondition struct {
	Operator     int    `xml:"Operator,attr"`
	PropertyName string `xml:"PropertyName,attr"`
	ValueLeft    string `xml:"ValueLeft,attr"`
	ValueRight   string `xml:"ValueRight,attr"`
}

type smartNode struct {
	Conditions      []smartCondition `xml:"CONDITION"`
	LogicalOperator int              `xml:"LogicalOperator,attr"`
}

const (
	logicalAny    = 2
	opContains    = 8
	opEndsWith    = 11
	opEqual       = 1
	opGreater     = 3
	opInRange     = 5
	opLess        = 4
	opNotContains = 9
	opNotEqual    = 2
	opStartsWith  = 10
)

func smartText(t masterdb.Track, property string) (string, bool) {
	switch property {
	case "album":
		return t.Album.Name, true
	case "artist":
		return t.Artist.Name, true
	case "comments":
		return t.Comment, true
	case "fileName":
		return filepath.Base(t.FolderPath), true
	case "genre":
		return t.Genre.Name, true
	case "key":
		return t.Key.Name, true
	case "label":
		return t.Label.Name, true
	case "originalArtist":
		return t.OriginalArtist.Name, true
	case "remixedBy":
		return t.Remixer.Name, true
	case "name":
		return t.Title, true
	}
	return "", false
}

func smartNumber(t masterdb.Track, property string) (float64, bool) {
	switch property {
	case "bpm":
		return float64(t.BPM), true
	case "counter":
		return float64(t.PlayCount), true
	case "duration":
		return float64(t.Length), true
	case "grouping":
		return float64(t.ColorID), true
	case "rating":
		return float64(t.Rating), true
	case "year":
		return float64(t.ReleaseYear), true
	}
	return 0, false
}

func smartDate(t masterdb.Track, property string) (string, bool) {
	switch property {
	case "dateCreated":
		if t.DateCreated.IsZero() {
			return "", true
		}
		return t.DateCreated.Format(time.DateOnly), true
	case "stockDate":
		return t.StockDate, true
	}
	return "", false
}

func compared[T cmp.Ordered](operator int, v, left, right T) bool {
	switch operator {
	case opEqual:
		return v == left
	case opNotEqual:
		return v != left
	case opGreater:
		return v > left
	case opLess:
		return v < left
	case opInRange:
		return v >= left && v <= right
	}
	return false
}

func (c smartCondition) match(t masterdb.Track) bool {
	if v, ok := smartText(t, c.PropertyName); ok {
		v, want := strings.ToUpper(v), strings.ToUpper(c.ValueLeft)
		switch c.Operator {
		case opEqual:
			return v == want
		case opNotEqual:
			return v != want
		case opContains:
			return strings.Contains(v, want)
		case opNotContains:
			return v != "" && !strings.Contains(v, want)
		case opStartsWith:
			return strings.HasPrefix(v, want)
		case opEndsWith:
			return strings.HasSuffix(v, want)
		}
		return false
	}
	if v, ok := smartNumber(t, c.PropertyName); ok {
		left, errLeft := strconv.ParseFloat(c.ValueLeft, 64)
		right, errRight := strconv.ParseFloat(c.ValueRight, 64)
		if errLeft != nil {
			return false
		}
		return (errRight == nil || c.Operator != opInRange) && compared(c.Operator, v, left, right)
	}
	if v, ok := smartDate(t, c.PropertyName); ok && v != "" {
		return compared(c.Operator, v, c.ValueLeft, c.ValueRight)
	}
	return false
}

func parseSmart(list string) (smartNode, error) {
	var n smartNode
	if err := xml.Unmarshal([]byte(list), &n); err != nil {
		return n, errors.Wrap(err, "library: smart playlist")
	}
	return n, nil
}

func (n smartNode) match(t masterdb.Track) bool {
	if len(n.Conditions) == 0 {
		return false
	}
	for _, c := range n.Conditions {
		ok := c.match(t)
		if n.LogicalOperator == logicalAny && ok {
			return true
		}
		if n.LogicalOperator != logicalAny && !ok {
			return false
		}
	}
	return n.LogicalOperator != logicalAny
}
