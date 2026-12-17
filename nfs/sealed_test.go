package nfs

import (
	"context"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/DEADBA5E/L1NK/session"
)

func TestSealed(t *testing.T) {
	k, err := session.ParseKey("7823ae8a95a751391eb4b1d5b2f28aeb3ee8ff53808cd7b2f3ce1e96c74d0815 a92bd2a466e91798b75e3f67")
	if err != nil {
		t.Fatal(err)
	}
	seal := func(b []byte) []byte {
		out, err := k.Seal(b)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	server := &Server{
		Addrs: []netip.Addr{netip.AddrFrom4([4]byte{127, 0, 0, 1})},
		Cipher: func(_ netip.AddrPort, request []byte) ([]byte, func([]byte) []byte, bool) {
			plain, ok := k.Open(request)
			return plain, seal, ok
		},
		Groups: []string{"127.0.0.1/255.0.0.0"},
	}
	if err := server.Listen(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error)
	go func() { done <- server.Serve(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	t.Run("GetPort", func(t *testing.T) {
		conn, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: server.PortmapPort})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = conn.Close() }()
		if err := conn.SetDeadline(time.Now().Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		req := encoder{}
		req.uint32(7, call, rpcVersion, portmapNumber, portmapVersion, portmapGetPort, authNull, 0, authNull, 0)
		req.uint32(mountNumber, mountVersion, protocolUDP, 0)
		if _, err := conn.Write(seal(req.b)); err != nil {
			t.Fatal(err)
		}
		buf := make([]byte, 1<<16)
		n, err := conn.Read(buf)
		if err != nil {
			t.Fatal(err)
		}
		plain, ok := k.Open(buf[:n])
		if !ok {
			t.Fatalf("reply %x does not open", buf[:n])
		}
		res := decoder{b: plain}
		for _, want := range []uint32{7, reply, msgAccepted, authNull, 0, success, uint32(server.MountPort)} {
			if got := res.uint32(); got != want || res.err != nil {
				t.Fatalf("reply %x: got %d, want %d", plain, got, want)
			}
		}
	})
	t.Run("Plaintext", func(t *testing.T) {
		if res := dial(t, server.PortmapPort).call(t, portmapProgram, procNull); len(res.b) != 0 {
			t.Fatalf("null result %x", res.b)
		}
	})
}
