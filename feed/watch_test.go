package feed_test

import (
	"bufio"
	"context"
	"net"
	"net/http"
	"testing"
	"time"

	l1nk "github.com/DEADBA5E/L1NK"
	"github.com/DEADBA5E/L1NK/feed"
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
				w := feed.NewWatcher("test", 0, nil)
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
			{name: "stops-while-waiting-for-a-player", test: func(t *testing.T) {
				traces := make(chan string, 64)
				w := feed.NewWatcher("test", 0, func(event string) { traces <- event })
				w.Addr, w.Link, w.Join = "127.0.0.1:0", "127.0.0.1", &l1nk.Config{DiscoveryAddr: "127.0.0.1", Mode: l1nk.ModeCDJ}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				done := make(chan error, 1)
				go func() { done <- w.Run(ctx) }()
				timeout := time.After(5 * time.Second)
				for waiting := false; !waiting; {
					select {
					case event := <-traces:
						waiting = event == "waiting for a player"
					case err := <-done:
						t.Fatalf("stopped before a player was heard: %v", err)
					case <-timeout:
						t.Fatal("never waited for a player")
					}
				}
				cancel()
				select {
				case err := <-done:
					if err != nil {
						t.Fatal(err)
					}
				case <-timeout:
					t.Fatal("still waiting after it was stopped")
				}
			}},
		} {
			t.Run(tc.name, func(t *testing.T) { tc.test(t) })
		}
	})
}
