package dbserver

import (
	"bufio"
	"encoding/binary"
	"io"
	"net"
	"strconv"
	"time"

	"github.com/cockroachdb/errors"
)

const renderPage = 64

type Client struct {
	Device byte
	Server byte
	conn   net.Conn
	r      *bufio.Reader
	txid   uint32
}

func QueryPort(host string, timeout time.Duration) (uint16, error) {
	return queryPort(net.JoinHostPort(host, strconv.Itoa(PortQueryPort)), timeout)
}

func queryPort(addr string, timeout time.Duration) (uint16, error) {
	c, err := net.DialTimeout("tcp4", addr, timeout)
	if err != nil {
		return 0, errors.Wrap(err, "dbserver: port query")
	}
	defer c.Close()
	if err := c.SetDeadline(time.Now().Add(timeout)); err != nil {
		return 0, err
	}
	name := append([]byte(portQueryName), 0)
	if _, err := c.Write(append(binary.BigEndian.AppendUint32(nil, uint32(len(name))), name...)); err != nil {
		return 0, errors.Wrap(err, "dbserver: port query")
	}
	var port [2]byte
	if _, err := io.ReadFull(c, port[:]); err != nil {
		return 0, errors.Wrap(err, "dbserver: port query")
	}
	return binary.BigEndian.Uint16(port[:]), nil
}

func Dial(host string, device byte, timeout time.Duration) (*Client, error) {
	return DialQuery(host, PortQueryPort, device, timeout)
}

func DialQuery(host string, query int, device byte, timeout time.Duration) (*Client, error) {
	var port uint16
	var err error
	for try := 0; try < 5; try++ {
		if port, err = queryPort(net.JoinHostPort(host, strconv.Itoa(query)), timeout); err == nil && port != 0xffff {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if err != nil {
		return nil, err
	}
	if port == 0xffff {
		return nil, errors.New("dbserver: server not ready")
	}
	conn, err := net.DialTimeout("tcp4", net.JoinHostPort(host, strconv.Itoa(int(port))), timeout)
	if err != nil {
		return nil, errors.Wrap(err, "dbserver: dial")
	}
	c := &Client{Device: device, conn: conn, r: bufio.NewReader(conn), txid: 1}
	if err := conn.SetDeadline(time.Now().Add(timeout)); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if _, err := conn.Write(Number(1).Append(nil)); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if _, err := ReadField(c.r); err != nil {
		_ = conn.Close()
		return nil, errors.Wrap(err, "dbserver: greeting")
	}
	setup, err := c.exchange(Message{Args: []Field{Number(uint32(device)), Number(0x14)}, TxID: 0xfffffffe, Type: TypeSetup}, 1)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	c.Server = byte(setup[0].Arg(0))
	return c, nil
}

func (c *Client) Close() error { return c.conn.Close() }

func (c *Client) exchange(m Message, replies int) ([]Message, error) {
	if err := c.conn.SetDeadline(time.Now().Add(30 * time.Second)); err != nil {
		return nil, err
	}
	if _, err := c.conn.Write(m.Append(nil)); err != nil {
		return nil, err
	}
	var out []Message
	for len(out) < replies || replies < 0 {
		r, err := ReadMessage(c.r)
		if err != nil {
			return out, err
		}
		if r.TxID != m.TxID {
			continue
		}
		out = append(out, r)
		if replies < 0 && r.Type == TypeFooter {
			break
		}
	}
	return out, nil
}

func numbers(args []uint32) []Field {
	fields := make([]Field, len(args))
	for i, a := range args {
		fields[i] = Number(a)
	}
	return fields
}

func (c *Client) next() uint32 {
	c.txid++
	return c.txid
}

func (c *Client) Request(typ uint16, args ...Field) ([]Message, error) {
	return c.exchange(Message{Args: args, TxID: c.next(), Type: typ}, 1)
}

func (c *Client) Menu(typ uint16, args ...uint32) ([]Message, error) {
	avail, err := c.exchange(Message{Args: numbers(args), TxID: c.next(), Type: typ}, 1)
	if err != nil {
		return nil, err
	}
	if avail[0].Type != TypeAvailable {
		return avail, nil
	}
	rmst := uint32(0)
	if len(args) > 0 {
		rmst = args[0]
	}
	return c.Render(rmst, avail[0].Arg(1))
}

// ! Page asks for up to limit rows of the menu opened last for rmst, from the row at offset, and returns
// ! them with the header before and the footer after.
func (c *Client) Page(rmst, offset, limit, total uint32) ([]Message, error) {
	return c.exchange(Message{Args: numbers([]uint32{rmst, offset, limit, 0, total, 0x0c, 1, 0}), TxID: c.next(), Type: TypeRender}, -1)
}

func (c *Client) Render(rmst, total uint32) ([]Message, error) {
	var items []Message
	for offset := uint32(0); offset < total; offset += renderPage {
		page, err := c.Page(rmst, offset, min(renderPage, total-offset), total)
		if err != nil {
			return items, err
		}
		for _, m := range page {
			if m.Type == TypeItem {
				items = append(items, m)
			}
		}
	}
	return items, nil
}

func Rmst(device, menu, slot, trackType byte) uint32 {
	return uint32(device)<<24 | uint32(menu)<<16 | uint32(slot)<<8 | uint32(trackType)
}
