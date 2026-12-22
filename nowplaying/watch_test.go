package nowplaying_test

import (
	"bufio"
	"context"
	"net"
	"net/http"
	"testing"
	"time"

	l1nk "github.com/DEADBA5E/L1NK"
	"github.com/DEADBA5E/L1NK/nowplaying"
)

func TestWatcher(t *testing.T) {
	t.Run("Run", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			test func(t *testing.T)
		}{
			{name: "stops-cleanly-with-subscribers", test: func(t *testing.T) {
				l, err := net.Listen("tcp4", "127.0.0.1:0")
				if err != nil {
					t.Fatal(err)
				}
				addr := l.Addr().String()
				_ = l.Close()
				w := nowplaying.NewWatcher("test", 0, nil)
				w.Addr, w.Link, w.Ports = addr, "127.0.0.1", []int{l1nk.BeatPort}
				ctx, cancel := context.WithCancel(context.Background())
				done := make(chan error, 1)
				go func() { done <- w.Run(ctx) }()
				var resp *http.Response
				eventually(t, func() bool {
					resp, err = http.Get("http://" + addr + "/api/events")
					return err == nil
				})
				defer resp.Body.Close()
				if _, err := bufio.NewReader(resp.Body).ReadString('\n'); err != nil {
					t.Fatal(err)
				}
				start := time.Now()
				cancel()
				if err := <-done; err != nil {
					t.Fatal(err)
				}
				if d := time.Since(start); d > 500*time.Millisecond {
					t.Fatalf("stopping took %v", d)
				}
			}},
		} {
			t.Run(tc.name, func(t *testing.T) { tc.test(t) })
		}
	})
}
