package nowplaying_test

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	l1nk "github.com/DEADBA5E/L1NK"
	"github.com/DEADBA5E/L1NK/nowplaying"
)

func feed(t *testing.T, name string, upstreams ...string) (*nowplaying.Store, *nowplaying.Art, *httptest.Server) {
	t.Helper()
	store, art := &nowplaying.Store{Name: name}, &nowplaying.Art{}
	api := &nowplaying.Server{Art: art, Store: store}
	if upstreams != nil {
		api.Upstreams = func() []string { return upstreams }
	}
	srv := httptest.NewServer(api.Handler())
	t.Cleanup(srv.Close)
	return store, art, srv
}

func get(t *testing.T, url string) (*http.Response, []byte) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, b
}

func TestServer(t *testing.T) {
	t.Run("API", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			test func(t *testing.T)
		}{
			{name: "decks", test: testDecks},
			{name: "events", test: testEvents},
			{name: "art", test: testServeArt},
			{name: "upstream-art", test: testUpstreamArt},
			{name: "art-not-forwarded-twice", test: testArtLoop},
		} {
			t.Run(tc.name, func(t *testing.T) { tc.test(t) })
		}
	})
	t.Run("Follow", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			test func(t *testing.T)
		}{
			{name: "merges-upstream-decks", test: testFollow},
			{name: "skips-own-echo", test: testEcho},
			{name: "takes-only-upstream-own-decks", test: testRelayed},
			{name: "reconnects-when-silent", test: testSilent},
		} {
			t.Run(tc.name, func(t *testing.T) { tc.test(t) })
		}
	})
}

func testDecks(t *testing.T) {
	store, _, srv := feed(t, "duo")
	store.Status(playing(1, 5, "master"))
	resp, b := get(t, srv.URL+"/api/decks")
	var snap nowplaying.Snapshot
	if err := json.Unmarshal(b, &snap); err != nil {
		t.Fatal(err)
	}
	if resp.Header.Get("Access-Control-Allow-Origin") != "*" || snap.Name != "duo" || snap.Focus != 1 || len(snap.Decks) != 1 || !snap.Decks[0].Master || snap.Decks[0].Origin != "duo" {
		t.Fatalf("decks %s", b)
	}
}

func testEvents(t *testing.T) {
	store, _, srv := feed(t, "duo")
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/events", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content type %q", ct)
	}
	r := bufio.NewReader(resp.Body)
	next := func() (string, string) {
		var typ, data string
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				t.Fatal(err)
			}
			line = strings.TrimSpace(line)
			switch {
			case line == "":
				return typ, data
			case strings.HasPrefix(line, "event: "):
				typ = line[7:]
			case strings.HasPrefix(line, "data: "):
				data = line[6:]
			}
		}
	}
	if typ, data := next(); typ != nowplaying.EventSnapshot || !strings.Contains(data, `"decks":[]`) {
		t.Fatalf("first event %s %s", typ, data)
	}
	store.Status(playing(2, 6))
	typ, data := next()
	var e nowplaying.Event
	if err := json.Unmarshal([]byte(data), &e); err != nil || typ != nowplaying.EventDeck || e.Deck.Player != 2 || e.Deck.TrackID != 6 {
		t.Fatalf("event %s %s", typ, data)
	}
	if typ, _ := next(); typ != nowplaying.EventFocus {
		t.Fatalf("event %s", typ)
	}
}

func testServeArt(t *testing.T) {
	_, art, srv := feed(t, "duo")
	img, _ := nowplaying.Decode(pngImage(t, 8, 8))
	hash := art.Put(img)
	resp, b := get(t, srv.URL+"/art/"+hash)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "image/png" || string(b) != string(img.Data) || !strings.Contains(resp.Header.Get("Cache-Control"), "immutable") {
		t.Fatalf("art %d %v", resp.StatusCode, resp.Header)
	}
	if resp, _ := get(t, srv.URL+"/art/missing"); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("missing art %d", resp.StatusCode)
	}
}

func testUpstreamArt(t *testing.T) {
	_, upArt, up := feed(t, "duo")
	img, _ := nowplaying.Decode(pngImage(t, 9, 9))
	hash := upArt.Put(img)
	_, art, srv := feed(t, "mac", strings.TrimPrefix(up.URL, "http://"))
	resp, b := get(t, srv.URL+"/art/"+hash)
	if resp.StatusCode != http.StatusOK || string(b) != string(img.Data) {
		t.Fatalf("art %d", resp.StatusCode)
	}
	if _, ok := art.Get(hash); !ok {
		t.Fatal("upstream art not kept")
	}
}

func testFollow(t *testing.T) {
	duo, _, up := feed(t, "duo")
	duo.Device(l1nk.Device{Address: loopback, Model: "OMNIS-DUO", Number: 11})
	duo.Status(playing(11, 5, "on-air"))
	mac := &nowplaying.Store{Name: "mac"}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- (&nowplaying.Follower{Store: mac, Upstream: up.URL}).Run(ctx) }()
	eventually(t, func() bool { _, ok := mac.Focus(); return ok })
	d, _ := mac.Focus()
	if d.Player != 11 || d.Origin != "duo" || d.Model != "OMNIS-DUO" || !d.OnAir {
		t.Fatalf("focus %+v", d)
	}
	duo.Status(playing(12, 6))
	eventually(t, func() bool { return len(mac.Snapshot().Decks) == 2 })
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if snap := mac.Snapshot(); len(snap.Decks) != 0 {
		t.Fatalf("decks %+v after the upstream went away", snap.Decks)
	}
}

func testEcho(t *testing.T) {
	s := &nowplaying.Store{Name: "mac"}
	s.Merge("duo", []nowplaying.Deck{{Origin: "mac", Player: 1}, {Origin: "duo", Player: 2}})
	s.MergeDeck("duo", nowplaying.Deck{Origin: "mac", Player: 3})
	if snap := s.Snapshot(); len(snap.Decks) != 1 || snap.Decks[0].Player != 2 {
		t.Fatalf("decks %+v", snap.Decks)
	}
}

func testSilent(t *testing.T) {
	connects := make(chan struct{}, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		connects <- struct{}{}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, `event: snapshot`+"\n"+`data: {"decks":[{"player":3,"playing":true}]}`+"\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer srv.Close()
	s := &nowplaying.Store{Name: "mac"}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- (&nowplaying.Follower{Retry: time.Millisecond, Silence: 20 * time.Millisecond, Store: s, Upstream: srv.URL}).Run(ctx)
	}()
	for range 2 {
		select {
		case <-connects:
		case <-time.After(time.Second):
			t.Fatal("follower did not reconnect to a silent upstream")
		}
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func testArtLoop(t *testing.T) {
	var hits atomic.Int32
	loop := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Header.Get("X-L1NK-Forwarded") == "" {
			t.Errorf("upstream art request not marked as forwarded")
		}
		http.NotFound(w, r)
	}))
	defer loop.Close()
	_, _, srv := feed(t, "mac", loop.URL)
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/art/abc", nil)
	req.Header.Set("X-L1NK-Forwarded", "1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp, _ := get(t, srv.URL+"/art/abc"); resp.StatusCode != http.StatusNotFound || hits.Load() != 1 {
		t.Fatalf("status %d after %d upstream hits", resp.StatusCode, hits.Load())
	}
}

func testRelayed(t *testing.T) {
	b, _, up := feed(t, "b")
	b.Merge("a", []nowplaying.Deck{{Origin: "a", Player: 1, Playing: true}})
	b.Status(playing(2, 6))
	c := &nowplaying.Store{Name: "c"}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- (&nowplaying.Follower{Store: c, Upstream: up.URL}).Run(ctx) }()
	eventually(t, func() bool { return len(c.Snapshot().Decks) > 0 })
	b.Status(playing(3, 7))
	eventually(t, func() bool { return len(c.Snapshot().Decks) == 2 })
	for _, d := range c.Snapshot().Decks {
		if d.Origin != "b" || d.Player == 1 {
			t.Fatalf("relayed deck %+v", d)
		}
	}
	cancel()
	<-done
}
