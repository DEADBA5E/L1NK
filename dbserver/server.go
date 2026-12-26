package dbserver

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net"
	"slices"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/cockroachdb/errors"
)

const (
	PortQueryPort    = 12523
	acceptRetry      = 100 * time.Millisecond
	portQueryName    = "RemoteDBServer"
	portQueryTimeout = 5 * time.Second
)

type Item struct {
	Artwork  uint32
	Flags    uint32
	ID       uint32
	Label    string
	Label2   string
	Label3   string
	Number   uint32
	Number2  uint32
	Number3  uint32
	Number4  uint32
	Position uint32
	Type     uint32
	Unknown  uint32
}

const maxLabel = 255

func clip(s string) string {
	units := utf16.Encode([]rune(s))
	if len(units) <= maxLabel {
		return s
	}
	units = units[:maxLabel]
	if utf16.IsSurrogate(rune(units[maxLabel-1])) {
		units = units[:maxLabel-1]
	}
	return string(utf16.Decode(units))
}

func labelLen(s string) uint32 { return uint32(len(utf16.Encode([]rune(s)))+1) * 2 }

func (it Item) Message(txid uint32) Message {
	it.Label, it.Label2, it.Label3 = clip(it.Label), clip(it.Label2), clip(it.Label3)
	return Message{Args: []Field{
		Number(it.Number), Number(it.ID), Number(labelLen(it.Label)), String(it.Label),
		Number(labelLen(it.Label2)), String(it.Label2), Number(it.Type), Number(it.Flags),
		Number(it.Artwork), Number(it.Position), Number(it.Unknown), Number(it.Number2),
		Number(it.Number3), Number(labelLen(it.Label3)), String(it.Label3), Number(it.Number4),
	}, TxID: txid, Type: TypeItem}
}

type Reply struct {
	Menu     []Item
	Messages []Message
}

type Handler interface {
	Handle(ctx context.Context, req Message) (Reply, error)
}

type Server struct {
	// ! Cipher returns the cipher for a peer on the encrypted link, or nil
	// ! when the peer speaks plaintext.
	Cipher  func(peer net.Addr) Cipher
	Device  byte
	Handler Handler
}

func (s *Server) Serve(ctx context.Context, query, db net.Listener) error {
	port := uint16(db.Addr().(*net.TCPAddr).Port)
	var wg sync.WaitGroup
	defer wg.Wait()
	ctx, cancel := context.WithCancel(ctx)
	defer func() {
		cancel()
		_ = query.Close()
		_ = db.Close()
	}()
	go func() {
		<-ctx.Done()
		_ = query.Close()
		_ = db.Close()
	}()
	errs := make(chan error, 2)
	accept := func(l net.Listener, handle func(net.Conn)) {
		for {
			c, err := l.Accept()
			if errors.Is(err, net.ErrClosed) || ctx.Err() != nil {
				if c != nil {
					_ = c.Close()
				}
				errs <- err
				return
			}
			if err != nil {
				time.Sleep(acceptRetry)
				continue
			}
			wg.Go(func() {
				defer c.Close()
				stop := context.AfterFunc(ctx, func() { _ = c.Close() })
				defer stop()
				handle(c)
			})
		}
	}
	wg.Go(func() { accept(query, func(c net.Conn) { _ = answerPortQuery(c, port) }) })
	wg.Go(func() { accept(db, func(c net.Conn) { _ = s.serveConn(ctx, c) }) })
	err := <-errs
	if ctx.Err() != nil {
		return nil
	}
	return errors.Wrap(err, "dbserver: accept")
}

func answerPortQuery(c net.Conn, port uint16) error {
	if err := c.SetDeadline(time.Now().Add(portQueryTimeout)); err != nil {
		return err
	}
	var n [4]byte
	if _, err := io.ReadFull(c, n[:]); err != nil {
		return err
	}
	size := binary.BigEndian.Uint32(n[:])
	if size > 64 {
		return errors.Newf("dbserver: port query of %d bytes", size)
	}
	name := make([]byte, size)
	if _, err := io.ReadFull(c, name); err != nil {
		return err
	}
	if !bytes.HasPrefix(name, []byte(portQueryName)) {
		return errors.Newf("dbserver: port query for %q", name)
	}
	_, err := c.Write(binary.BigEndian.AppendUint16(nil, port))
	return err
}

func (s *Server) serveConn(ctx context.Context, c net.Conn) error {
	r := bufio.NewReader(c)
	greeting, err := ReadField(r)
	if err != nil {
		return err
	}
	if _, err := c.Write(greeting.Append(nil)); err != nil {
		return err
	}
	var sealer Cipher
	menus := map[uint32][]Item{}
	for {
		var req Message
		if sealer != nil {
			req, err = ReadSealedMessage(r, sealer)
		} else {
			req, err = ReadMessage(r)
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		var out []Message
		switch req.Type {
		case TypeSetup:
			setup := Message{Args: []Field{Number(uint32(s.Device)), Number(0x14)}, TxID: req.TxID, Type: TypeSetup}
			if _, err := c.Write(setup.Append(nil)); err != nil {
				return err
			}
			if s.Cipher != nil {
				sealer = s.Cipher(c.RemoteAddr())
			}
			continue
		case TypeTeardown:
			return nil
		case TypeRender:
			out = render(req, menus[req.Arg(0)])
		case TypeOffset:
			at := slices.IndexFunc(menus[req.Arg(0)], func(it Item) bool { return it.ID == req.Arg(1) })
			out = []Message{{Args: []Field{Number(uint32(TypeOffset)), Number(uint32(at))}, TxID: req.TxID, Type: TypeAvailable}}
		default:
			reply, err := s.Handler.Handle(ctx, req)
			if err != nil && reply.Menu == nil && len(reply.Messages) == 0 {
				reply = Reply{Menu: []Item{}}
			}
			if reply.Menu != nil {
				menus[req.Arg(0)] = reply.Menu
				out = append(out, Message{Args: []Field{Number(uint32(req.Type)), Number(uint32(len(reply.Menu)))}, TxID: req.TxID, Type: TypeAvailable})
			}
			for _, m := range reply.Messages {
				m.TxID = req.TxID
				out = append(out, m)
			}
			if reply.Menu == nil && len(reply.Messages) == 0 {
				delete(menus, req.Arg(0))
				out = append(out, Message{Args: []Field{Number(uint32(req.Type)), Number(0)}, TxID: req.TxID, Type: TypeAvailable})
			}
		}
		var b []byte
		for _, m := range out {
			if sealer == nil {
				b = m.Append(b)
			} else if b, err = m.AppendSealed(b, sealer); err != nil {
				return err
			}
		}
		if _, err := c.Write(b); err != nil {
			return err
		}
	}
}

func render(req Message, menu []Item) []Message {
	offset, limit := int(req.Arg(1)), int(req.Arg(2))
	out := []Message{{Args: []Field{Number(1), Number(req.Arg(1))}, TxID: req.TxID, Type: TypeHeader}}
	for i := offset; i < len(menu) && i < offset+limit; i++ {
		out = append(out, menu[i].Message(req.TxID))
	}
	return append(out, Message{TxID: req.TxID, Type: TypeFooter})
}
