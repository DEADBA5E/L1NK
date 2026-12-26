package dbserver_test

import (
	"bufio"
	"context"
	"encoding/binary"
	"io"
	"net"
	"strconv"
	"testing"
	"time"

	"github.com/DEADBA5E/L1NK/dbserver"
	"github.com/cockroachdb/errors"
)

type handler struct{}

func (handler) Handle(_ context.Context, req dbserver.Message) (dbserver.Reply, error) {
	switch req.Type {
	case 0x1105:
		return dbserver.Reply{Menu: []dbserver.Item{
			{ID: 1, Label: "One", Type: 8},
			{ID: 2, Label: "Two", Type: 8},
			{ID: 3, Label: "Three", Type: 1},
		}}, nil
	case dbserver.TypeAnlzTag:
		return dbserver.Reply{Messages: []dbserver.Message{{Args: []dbserver.Field{dbserver.Blob([]byte("PWV5"))}, Type: 0x4f02}}}, nil
	case dbserver.TypeBeatGrid:
		return dbserver.Reply{Messages: []dbserver.Message{{Args: []dbserver.Field{dbserver.Number(uint32(dbserver.TypeBeatGrid)), dbserver.Number(0), dbserver.Number(0), dbserver.Blob(nil), dbserver.Number(0)}, Type: 0x4602}}}, errors.New("no grid")
	case dbserver.TypeMetadata:
		return dbserver.Reply{}, errors.New("no track")
	}
	return dbserver.Reply{}, nil
}

type client struct {
	conn net.Conn
	r    *bufio.Reader
	t    *testing.T
	txid uint32
}

func serve(t *testing.T) string {
	t.Helper()
	query, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	db, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- (&dbserver.Server{Device: 0x11, Handler: handler{}}).Serve(ctx, query, db) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	return query.Addr().String()
}

func portQuery(t *testing.T, addr string, query []byte) (uint16, error) {
	t.Helper()
	q, err := net.Dial("tcp4", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	if err := q.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := q.Write(query); err != nil {
		return 0, err
	}
	var port [2]byte
	if _, err := io.ReadFull(q, port[:]); err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint16(port[:]), nil
}

func goodQuery() []byte {
	name := append([]byte("RemoteDBServer"), 0)
	return append(binary.BigEndian.AppendUint32(nil, uint32(len(name))), name...)
}

func dial(t *testing.T) (*client, uint16) {
	t.Helper()
	addr := serve(t)
	q, err := net.Dial("tcp4", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	name := append([]byte("RemoteDBServer"), 0)
	if _, err := q.Write(append(binary.BigEndian.AppendUint32(nil, uint32(len(name))), name...)); err != nil {
		t.Fatal(err)
	}
	var port [2]byte
	if _, err := io.ReadFull(q, port[:]); err != nil {
		t.Fatal(err)
	}
	conn, err := net.Dial("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(int(binary.BigEndian.Uint16(port[:])))))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	c := &client{conn: conn, r: bufio.NewReader(conn), t: t, txid: 1}
	if _, err := conn.Write(dbserver.Number(1).Append(nil)); err != nil {
		t.Fatal(err)
	}
	if g, err := dbserver.ReadField(c.r); err != nil || g.Number != 1 {
		t.Fatalf("greeting %+v %v", g, err)
	}
	return c, binary.BigEndian.Uint16(port[:])
}

func (c *client) send(typ uint16, args ...uint32) []dbserver.Message {
	c.t.Helper()
	m := dbserver.Message{TxID: c.txid, Type: typ}
	c.txid++
	for _, a := range args {
		m.Args = append(m.Args, dbserver.Number(a))
	}
	if _, err := c.conn.Write(m.Append(nil)); err != nil {
		c.t.Fatal(err)
	}
	var out []dbserver.Message
	for {
		r, err := dbserver.ReadMessage(c.r)
		if err != nil {
			c.t.Fatal(err)
		}
		if r.TxID != m.TxID {
			c.t.Fatalf("reply txid %d for %d", r.TxID, m.TxID)
		}
		out = append(out, r)
		if typ != dbserver.TypeRender || r.Type == dbserver.TypeFooter {
			return out
		}
	}
}

func TestServer(t *testing.T) {
	t.Run("Session", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			run  func(t *testing.T, c *client)
		}{
			{name: "setup", run: func(t *testing.T, c *client) {
				r := c.send(dbserver.TypeSetup, 1, 0x14)
				if r[0].Type != dbserver.TypeSetup || r[0].Arg(0) != 0x11 {
					t.Fatalf("setup reply %+v", r[0])
				}
			}},
			{name: "menu", run: func(t *testing.T, c *client) {
				r := c.send(0x1105, 0x1010401, 0, 0, 1)
				if r[0].Type != dbserver.TypeAvailable || r[0].Arg(0) != 0x1105 || r[0].Arg(1) != 3 {
					t.Fatalf("available %+v", r[0])
				}
				page := c.send(dbserver.TypeRender, 0x1010401, 1, 5, 0, 3, 0xc, 1, 0)
				if len(page) != 4 || page[0].Type != dbserver.TypeHeader || page[3].Type != dbserver.TypeFooter {
					t.Fatalf("render %+v", page)
				}
				if page[0].Arg(1) != 1 {
					t.Fatalf("header %+v, want the page's first row", page[0])
				}
				if page[1].Arg(1) != 2 || page[1].Args[3].String != "Two" || page[2].Arg(6) != 1 {
					t.Fatalf("items %+v %+v", page[1], page[2])
				}
			}},
			{name: "blob", run: func(t *testing.T, c *client) {
				r := c.send(dbserver.TypeAnlzTag, 0x1080401, 7, 0x35565750, 0x545845)
				if r[0].Type != 0x4f02 || string(r[0].Args[0].Blob) != "PWV5" {
					t.Fatalf("tag reply %+v", r[0])
				}
			}},
			{name: "error-reply", run: func(t *testing.T, c *client) {
				r := c.send(dbserver.TypeBeatGrid, 0x1080401, 7)
				if r[0].Type != 0x4602 || r[0].Arg(0) != uint32(dbserver.TypeBeatGrid) || len(r[0].Args[3].Blob) != 0 {
					t.Fatalf("error reply %+v", r[0])
				}
			}},
			{name: "error-empty", run: func(t *testing.T, c *client) {
				r := c.send(dbserver.TypeMetadata, 0x1020401, 404)
				if r[0].Type != dbserver.TypeAvailable || r[0].Arg(0) != uint32(dbserver.TypeMetadata) || r[0].Arg(1) != 0 {
					t.Fatalf("error menu %+v", r[0])
				}
			}},
			{name: "rekordbox-empty", run: func(t *testing.T, c *client) {
				r := c.send(0x3007, 0xb080401, 0)
				if len(r) != 1 || r[0].Type != dbserver.TypeAvailable || len(r[0].Args) != 2 || r[0].Arg(0) != 0x3007 || r[0].Arg(1) != 0 {
					t.Fatalf("reply %+v, want rekordbox's Available(0x3007, 0)", r)
				}
			}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				c, port := dial(t)
				if port == 0 {
					t.Fatal("no port")
				}
				tc.run(t, c)
			})
		}
	})
	t.Run("PortQuery", func(t *testing.T) {
		for _, tc := range []struct {
			name  string
			query []byte
		}{
			{name: "short", query: append(binary.BigEndian.AppendUint32(nil, 5), "Remot"...)},
			{name: "wrong-name", query: append(binary.BigEndian.AppendUint32(nil, 15), "SomethingElse!\x00"...)},
			{name: "too-long", query: binary.BigEndian.AppendUint32(nil, 1<<20)},
		} {
			t.Run(tc.name, func(t *testing.T) {
				addr := serve(t)
				if port, err := portQuery(t, addr, tc.query); err == nil {
					t.Fatalf("answered bad query with port %d", port)
				}
				if port, err := portQuery(t, addr, goodQuery()); err != nil || port == 0 {
					t.Fatalf("server stopped answering: port %d, %v", port, err)
				}
			})
		}
	})
	t.Run("Client", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			verify func(t *testing.T, c *dbserver.Client)
		}{
			{name: "setup", verify: func(t *testing.T, c *dbserver.Client) {
				if c.Server != 0x11 {
					t.Fatalf("server device %#x", c.Server)
				}
			}},
			{name: "menu", verify: func(t *testing.T, c *dbserver.Client) {
				items, err := c.Menu(0x1105, dbserver.Rmst(1, 2, 4, 1), 0, 0, 1)
				if err != nil || len(items) != 3 || items[2].Args[3].String != "Three" {
					t.Fatalf("menu %+v %v", items, err)
				}
			}},
			{name: "request", verify: func(t *testing.T, c *dbserver.Client) {
				r, err := c.Request(dbserver.TypeAnlzTag, dbserver.Number(dbserver.Rmst(1, 8, 4, 1)), dbserver.Number(7))
				if err != nil || r[0].Type != 0x4f02 || string(r[0].Args[0].Blob) != "PWV5" {
					t.Fatalf("request %+v %v", r, err)
				}
			}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				addr := serve(t)
				host, port, err := net.SplitHostPort(addr)
				if err != nil {
					t.Fatal(err)
				}
				p, err := strconv.Atoi(port)
				if err != nil {
					t.Fatal(err)
				}
				c, err := dbserver.DialQuery(host, p, 1, 2*time.Second)
				if err != nil {
					t.Fatal(err)
				}
				defer c.Close()
				tc.verify(t, c)
			})
		}
	})
}
