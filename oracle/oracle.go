package oracle

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/DEADBA5E/L1NK/dbserver"
	"github.com/DEADBA5E/L1NK/library"
	"github.com/DEADBA5E/L1NK/masterdb"
)

const readableBlob = 4096

type Record struct {
	Args    []any    `json:"args"`
	Error   string   `json:"error,omitempty"`
	Items   [][]any  `json:"items,omitempty"`
	Replies [][]any  `json:"replies,omitempty"`
	Request string   `json:"request"`
	Types   []string `json:"types,omitempty"`
}

func (r Record) Key() string {
	b, _ := json.Marshal(r.Args)
	return r.Request + " " + string(b)
}

type prober struct {
	c       *dbserver.Client
	device  byte
	records []Record
	seen    map[string][][]any
	sorts   []uint32
	width   int
}

func field(f dbserver.Field) any {
	switch f.Kind {
	case dbserver.KindString:
		return f.String
	case dbserver.KindBlob:
		if len(f.Blob) <= readableBlob {
			return "blob:" + hex.EncodeToString(f.Blob)
		}
		sum := sha256.Sum256(f.Blob)
		return fmt.Sprintf("blob:%d:%s", len(f.Blob), hex.EncodeToString(sum[:8]))
	}
	return float64(f.Number)
}

func fields(m dbserver.Message) []any {
	out := make([]any, len(m.Args))
	for i, a := range m.Args {
		out[i] = field(a)
	}
	return out
}

func (p *prober) rmst(menu byte) uint32 { return dbserver.Rmst(p.device, menu, 4, 1) }

func record(typ uint16, args []any, msgs []dbserver.Message, err error) Record {
	r := Record{Args: args, Request: fmt.Sprintf("%#06x", typ)}
	for _, m := range msgs {
		if m.Type == dbserver.TypeItem {
			r.Items = append(r.Items, fields(m))
		} else {
			r.Replies = append(r.Replies, fields(m))
			r.Types = append(r.Types, fmt.Sprintf("%#06x", m.Type))
		}
	}
	if err != nil {
		r.Error = err.Error()
	}
	return r
}

func numbers(args []uint32) []any {
	out := make([]any, len(args))
	for i, a := range args {
		out[i] = float64(a)
	}
	return out
}

func (p *prober) menu(typ uint16, args ...uint32) [][]any {
	key := fmt.Sprint(typ, args)
	if items, ok := p.seen[key]; ok {
		return items
	}
	msgs, err := p.c.Menu(typ, args...)
	r := record(typ, numbers(args), msgs, err)
	p.records = append(p.records, r)
	p.seen[key] = r.Items
	return r.Items
}

func (p *prober) request(typ uint16, args ...uint32) {
	key := fmt.Sprint("request", typ, args)
	if _, ok := p.seen[key]; ok {
		return
	}
	p.seen[key] = nil
	fs := make([]dbserver.Field, len(args))
	for i, a := range args {
		fs[i] = dbserver.Number(a)
	}
	msgs, err := p.c.Request(typ, fs...)
	p.records = append(p.records, record(typ, numbers(args), msgs, err))
}

func (p *prober) search(text string) {
	units := len(utf16.Encode([]rune(text))) + 1
	fs := []dbserver.Field{dbserver.Number(p.rmst(1)), dbserver.Number(0), dbserver.Number(uint32(units * 2)), dbserver.String(strings.ToUpper(text)), dbserver.Number(0)}
	args := make([]any, len(fs))
	for i, f := range fs {
		args[i] = field(f)
	}
	msgs, err := p.c.Request(0x1300, fs...)
	if err == nil && len(msgs) == 1 && msgs[0].Type == dbserver.TypeAvailable {
		var items []dbserver.Message
		items, err = p.c.Render(p.rmst(1), msgs[0].Arg(1))
		msgs = append(msgs, items...)
	}
	p.records = append(p.records, record(0x1300, args, msgs, err))
}

func num(item []any, i int) uint32 {
	if i < len(item) {
		if n, ok := item[i].(float64); ok {
			return uint32(n)
		}
	}
	return 0
}

func first(items [][]any, n int) [][]any { return items[:min(n, len(items))] }

func (p *prober) playlists(folder uint32, depth int) {
	for _, it := range p.menu(0x1105, p.rmst(2), 0, folder, 1) {
		id, typ := num(it, 1), num(it, 6)
		if typ == 1 && depth < 4 {
			p.playlists(id, depth+1)
		} else if typ == 8 {
			p.menu(0x1105, p.rmst(2), 0, id, 0)
		}
	}
}

// ! drill opens rows of a menu, and of the menus they lead to, passing on the ID of each row above, and lists what is at
// ! the end in every sort order.
func (p *prober) drill(types ...uint16) {
	var open func(depth int, path []uint32)
	open = func(depth int, path []uint32) {
		list := func(sort uint32) [][]any {
			return p.menu(types[depth], append([]uint32{p.rmst(byte(min(depth+1, 2))), sort}, path...)...)
		}
		if depth == len(types)-1 {
			for _, s := range p.sorts {
				list(s)
			}
			return
		}
		for _, it := range first(list(0), p.width) {
			open(depth+1, append(slices.Clone(path), num(it, 1)))
		}
	}
	open(0, nil)
}

func (p *prober) banks(parent uint32) {
	for _, bank := range p.menu(0x2001, p.rmst(8), parent, 1, 0) {
		id := num(bank, 1)
		if num(bank, 6) == 1 {
			p.banks(id)
			continue
		}
		p.menu(0x2001, p.rmst(8), id, 0, 0)
		p.menu(0x2001, p.rmst(8), id, 0, 8)
		p.request(0x2301, p.rmst(8), id, 3)
		p.request(0x2301, p.rmst(8), id, 8)
	}
}

// ! Probe sends the CDJ-3000's browse and load requests to a dbserver, as a CDJ posing as
// ! device: every top-level list, each sort order, drill-downs from the first width rows, the
// ! playlist tree, searches, and the data requests for the first tracks.
func Probe(c *dbserver.Client, device byte, sortedPlaylist string, width int) []Record {
	p := &prober{c: c, device: device, seen: map[string][][]any{}, width: width}
	p.menu(0x1000, p.rmst(1), 0, 0x05cfffff)
	p.menu(0x3007, p.rmst(8), 0)
	p.sorts = []uint32{0}
	for _, it := range p.menu(0x1400, p.rmst(5), 0, 0) {
		if id := num(it, 1); id != 0 {
			p.sorts = append(p.sorts, id)
		}
	}
	for _, typ := range []uint16{0x1001, 0x1002, 0x1003, 0x1006, 0x1007, 0x1008, 0x100a, 0x100d, 0x1010, 0x1011, 0x1012, 0x1013, 0x1014} {
		p.menu(typ, p.rmst(1), 0)
	}
	var tracks [][]any
	for _, s := range p.sorts {
		if items := p.menu(0x1004, p.rmst(1), s); s == 0 {
			tracks = items
		}
	}
	p.drill(0x1002, 0x1102, 0x1202)
	p.drill(0x1003, 0x1103)
	for _, key := range first(p.menu(0x1014, p.rmst(1), 0), p.width) {
		p.menu(0x1114, p.rmst(2), 0, num(key, 1))
		for d := uint32(0); d <= 2; d++ {
			p.menu(0x1214, p.rmst(2), 0, num(key, 1), d)
		}
	}
	for _, h := range p.menu(0x1012, p.rmst(1), 0) {
		p.menu(0x1112, p.rmst(2), 0, num(h, 1))
	}
	p.drill(0x1001, 0x1101, 0x1201, 0x1301)
	p.drill(0x100a, 0x110a, 0x120a, 0x130a)
	p.drill(0x1302, 0x1402, 0x1502)
	p.drill(0x1602, 0x1702, 0x1802)
	p.drill(0x1006, 0x1106, 0x1206)
	p.drill(0x1008, 0x1108, 0x1208)
	p.drill(0x1708, 0x1808, 0x1908, 0x1a08)
	for _, typ := range []uint16{0x1007, 0x100d, 0x1010, 0x1011} {
		p.drill(typ, typ+0x100)
	}
	p.playlists(0, 0)
	for _, it := range p.menu(0x1105, p.rmst(2), 0, 0, 1) {
		if num(it, 6) == 8 && it[3] == sortedPlaylist {
			for _, s := range p.sorts {
				p.menu(0x1105, p.rmst(2), s, num(it, 1), 0)
			}
		}
	}
	for _, text := range []string{"BEAST", "OSLO", "A", "É", "1", "#", "ZZZZ"} {
		p.search(text)
	}
	for i, t := range first(tracks, 25) {
		id, art := num(t, 1), num(t, 8)
		p.menu(0x2002, p.rmst(2), id)
		p.menu(0x2102, p.rmst(8), id)
		p.request(0x2003, p.rmst(8), art, 1)
		p.request(0x2003, p.rmst(8), art, 2)
		p.request(0x2103, p.rmst(8), art, 1)
		p.menu(0x1017, p.rmst(2), 0, id)
		if i < 2*p.width {
			p.request(0x2b04, p.rmst(8), id, 0)
			p.request(0x2204, p.rmst(8), id)
			p.request(0x2504, p.rmst(8), id)
			p.request(0x2904, p.rmst(8), id, 0)
			p.request(0x2c04, p.rmst(8), id, 0x35565750, 0x545845)
			p.request(0x2d04, p.rmst(8), id, 0x36565750, 0x584532)
			p.request(0x2d04, p.rmst(8), id, 0x37565750, 0x584532)
		}
	}
	p.banks(0)
	p.request(0x3006, p.rmst(9))
	if len(tracks) > 0 {
		p.request(0x3100, p.rmst(1), num(tracks[0], 1), 0, 1)
	}
	return p.records
}

// ! Serve starts L1NK's dbserver for a rekordbox library on loopback ports and returns the
// ! host and port-query port to dial, so a probe can run against it without a network.
func Serve(ctx context.Context, db, share string) (string, int, func() error, error) {
	lib, err := masterdb.Open(db)
	if err != nil {
		return "", 0, nil, err
	}
	l := &library.Library{Share: share, Source: lib}
	if err := l.Load(); err != nil {
		_ = lib.Close()
		return "", 0, nil, err
	}
	query, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		_ = lib.Close()
		return "", 0, nil, err
	}
	conn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		_ = lib.Close()
		_ = query.Close()
		return "", 0, nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- (&dbserver.Server{Device: 0x11, Handler: l}).Serve(ctx, query, conn) }()
	stop := func() error {
		cancel()
		err := <-done
		if cerr := lib.Close(); err == nil {
			err = cerr
		}
		return err
	}
	return "127.0.0.1", query.Addr().(*net.TCPAddr).Port, stop, nil
}
