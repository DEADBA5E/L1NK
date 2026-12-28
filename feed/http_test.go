package feed_test

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	l1nk "github.com/DEADBA5E/L1NK"
	"github.com/DEADBA5E/L1NK/feed"
)

func newFeed(t *testing.T, name string, upstreams ...string) (*feed.Store, *feed.Art, *httptest.Server) {
	t.Helper()
	store, art := &feed.Store{Name: name}, &feed.Art{}
	api := &feed.Server{Art: art, Store: store, Waveforms: art}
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
			{name: "upstream-path", test: testUpstreamPath},
			{name: "art-not-forwarded-twice", test: testArtLoop},
			{name: "web", test: testWeb},
			{name: "web-unreachable", test: testWebUnreachable},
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

func webFeed(t *testing.T, site string) *httptest.Server {
	t.Helper()
	web, err := url.Parse(site)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer((&feed.Server{Art: &feed.Art{}, Store: &feed.Store{Name: "studio"}, Web: web}).Handler())
	t.Cleanup(srv.Close)
	return srv
}

func testWeb(t *testing.T) {
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "session", Value: "site"})
		_, _ = io.WriteString(w, r.Host+r.URL.Path+r.Header.Get("Authorization")+r.Header.Get("Cookie"))
	}))
	defer site.Close()
	srv := webFeed(t, site.URL)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+"/play/", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.SetBasicAuth("another", "local-app")
	req.AddCookie(&http.Cookie{Name: "session", Value: "another-local-app"})
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.TrimPrefix(site.URL, "http://") + "/play/"; string(b) != want {
		t.Errorf("web app answered %q, want %q", b, want)
	}
	if got := resp.Cookies(); len(got) != 0 {
		t.Errorf("web app set cookies for localhost: %v", got)
	}
	post, err := http.Post(srv.URL+"/play/", "text/plain", strings.NewReader("private"))
	if err != nil {
		t.Fatal(err)
	}
	defer post.Body.Close()
	if post.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("post answered %d, want 405", post.StatusCode)
	}
	if got := resp.Header.Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("web app is open to other origins: %q", got)
	}
	resp, b = get(t, srv.URL+"/api/decks")
	if !strings.Contains(string(b), `"studio"`) || resp.Header.Get("Access-Control-Allow-Origin") != "*" {
		t.Errorf("feed answered %q with %v", b, resp.Header)
	}
}

func testWebUnreachable(t *testing.T) {
	site := httptest.NewServer(http.NotFoundHandler())
	site.Close()
	srv := webFeed(t, site.URL)
	if resp, _ := get(t, srv.URL+"/play/"); resp.StatusCode != http.StatusBadGateway {
		t.Errorf("status %d, want 502", resp.StatusCode)
	}
}

func testDecks(t *testing.T) {
	store, _, srv := newFeed(t, "duo")
	store.Status(playing(1, 5, "master"))
	resp, b := get(t, srv.URL+"/api/decks")
	var snap feed.Snapshot
	if err := json.Unmarshal(b, &snap); err != nil {
		t.Fatal(err)
	}
	if resp.Header.Get("Access-Control-Allow-Origin") != "*" || snap.Name != "duo" || snap.Focus != 1 || len(snap.Decks) != 1 || !snap.Decks[0].Master || snap.Decks[0].Origin != "duo" {
		t.Fatalf("decks %s", b)
	}
}

func testEvents(t *testing.T) {
	store, _, srv := newFeed(t, "duo")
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
	if typ, data := next(); typ != feed.EventSnapshot || !strings.Contains(data, `"decks":[]`) {
		t.Fatalf("first event %s %s", typ, data)
	}
	store.Status(playing(2, 6))
	typ, data := next()
	var e feed.Event
	if err := json.Unmarshal([]byte(data), &e); err != nil || typ != feed.EventDeck || e.Deck.Player != 2 || e.Deck.TrackID != 6 {
		t.Fatalf("event %s %s", typ, data)
	}
	if typ, _ := next(); typ != feed.EventFocus {
		t.Fatalf("event %s", typ)
	}
}

func testServeArt(t *testing.T) {
	_, art, srv := newFeed(t, "duo")
	img, _ := feed.Decode(pngImage(t, 8, 8))
	hash := art.Put(img)
	resp, b := get(t, srv.URL+"/art/"+hash)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "image/png" || string(b) != string(img.Data) || !strings.Contains(resp.Header.Get("Cache-Control"), "immutable") {
		t.Fatalf("art %d %v", resp.StatusCode, resp.Header)
	}
	wave := art.Put(feed.Image{Data: []byte{1, 2, 3}, Type: "application/octet-stream"})
	if resp, b := get(t, srv.URL+"/waveform/"+wave); resp.StatusCode != http.StatusOK || string(b) != "\x01\x02\x03" {
		t.Fatalf("waveform %d %q", resp.StatusCode, b)
	}
	if resp, _ := get(t, srv.URL+"/art/missing"); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("missing art %d", resp.StatusCode)
	}
}

func testUpstreamArt(t *testing.T) {
	_, upArt, up := newFeed(t, "duo")
	img, _ := feed.Decode(pngImage(t, 9, 9))
	hash := upArt.Put(img)
	_, art, srv := newFeed(t, "mac", strings.TrimPrefix(up.URL, "http://"))
	resp, b := get(t, srv.URL+"/art/"+hash)
	if resp.StatusCode != http.StatusOK || string(b) != string(img.Data) {
		t.Fatalf("art %d", resp.StatusCode)
	}
	if _, ok := art.Get(hash); !ok {
		t.Fatal("upstream art not kept")
	}
	wave := upArt.Put(feed.Image{Data: []byte{1, 2, 3}, Type: "application/octet-stream"})
	if resp, b := get(t, srv.URL+"/waveform/"+wave); resp.StatusCode != http.StatusOK || string(b) != "\x01\x02\x03" {
		t.Fatalf("waveform %d %q", resp.StatusCode, b)
	}
}

func testUpstreamPath(t *testing.T) {
	asked := make(chan string, 1)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked <- r.RequestURI
		http.NotFound(w, r)
	}))
	defer up.Close()
	_, _, srv := newFeed(t, "mac", up.URL)
	const path = "/art/a%3Fb%2F..%2Fc"
	get(t, srv.URL+path)
	if got := <-asked; got != path {
		t.Fatalf("asked upstream for %s, want %s", got, path)
	}
}

func testFollow(t *testing.T) {
	duo, _, up := newFeed(t, "duo")
	duo.Device(l1nk.Device{Address: loopback, Model: "OMNIS-DUO", Number: 11})
	duo.Status(playing(11, 5, "on-air"))
	mac := &feed.Store{Name: "mac"}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- (&feed.Follower{Store: mac, Upstream: up.URL}).Run(ctx) }()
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
	s := &feed.Store{Name: "mac"}
	s.Merge("duo", []feed.Deck{{Origin: "mac", Player: 1}, {Origin: "duo", Player: 2}})
	s.MergeDeck("duo", feed.Deck{Origin: "mac", Player: 3})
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
	s := &feed.Store{Name: "mac"}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- (&feed.Follower{Retry: time.Millisecond, Silence: 20 * time.Millisecond, Store: s, Upstream: srv.URL}).Run(ctx)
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
	_, _, srv := newFeed(t, "mac", loop.URL)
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
	b, _, up := newFeed(t, "b")
	b.Merge("a", []feed.Deck{{Origin: "a", Player: 1, Playing: true}})
	b.Status(playing(2, 6))
	c := &feed.Store{Name: "c"}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- (&feed.Follower{Store: c, Upstream: up.URL}).Run(ctx) }()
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
