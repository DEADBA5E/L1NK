package feed

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cockroachdb/errors"
)

const (
	APIPath        = "/api"
	DefaultPort    = 8791
	Heartbeat      = 5 * time.Second
	Silence        = 3 * Heartbeat
	forwarded      = "X-L1NK-Forwarded"
	maxArt         = 16 << 20
	reconnectAfter = 2 * time.Second
)

type Server struct {
	Art       *Art
	Client    *http.Client
	Store     *Store
	Trace     func(string)
	Upstreams func() []string
	Waveforms *Art
	Web       *url.URL
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+APIPath+"/decks", s.decks)
	mux.HandleFunc("GET "+APIPath+"/events", s.events)
	mux.Handle("GET /art/{hash}", s.stored(s.Art, Decode))
	mux.Handle("GET /waveform/{hash}", s.stored(s.Waveforms, decodeWaveform))
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		mux.ServeHTTP(w, r)
	})
	if s.Web == nil {
		return api
	}
	root := http.NewServeMux()
	root.Handle("GET "+APIPath+"/", api)
	root.Handle("GET /art/", api)
	root.Handle("GET /waveform/", api)
	root.Handle("GET /", s.web())
	return root
}

func (s *Server) web() http.Handler {
	return &httputil.ReverseProxy{
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if r.Context().Err() == nil && s.Trace != nil {
				s.Trace("web " + r.URL.Path + ": " + err.Error())
			}
			http.Error(w, "can't reach "+s.Web.Host, http.StatusBadGateway)
		},
		ModifyResponse: func(r *http.Response) error {
			r.Header.Del("Set-Cookie")
			return nil
		},
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(s.Web)
			r.Out.Header.Del("Authorization")
			r.Out.Header.Del("Cookie")
		},
	}
}

func (s *Server) decks(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(s.Store.Snapshot())
}

func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	snap, events, cancel := s.Store.Subscribe()
	defer cancel()
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Content-Type", "text/event-stream")
	send := func(typ string, v any) bool {
		b, err := json.Marshal(v)
		if err != nil {
			return false
		}
		_, err = io.WriteString(w, "event: "+typ+"\ndata: "+string(b)+"\n\n")
		flusher.Flush()
		return err == nil
	}
	if !send(EventSnapshot, snap) {
		return
	}
	tick := time.NewTicker(Heartbeat)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case e := <-events:
			if !send(e.Type, e) {
				return
			}
		case <-tick.C:
			if !send(EventSnapshot, s.Store.Snapshot()) {
				return
			}
		}
	}
}

func decodeWaveform(b []byte) (Image, bool) { return Image{Data: b, Type: waveformType}, true }

func (s *Server) stored(kept *Art, decode func([]byte) (Image, bool)) http.Handler {
	if kept == nil {
		return http.NotFoundHandler()
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hash := r.PathValue("hash")
		img, ok := kept.Get(hash)
		if !ok && s.Upstreams != nil && r.Header.Get(forwarded) == "" {
			if img, ok = s.fetch(r.Context(), r.URL.EscapedPath(), hash, decode); ok {
				kept.Put(img)
			}
		}
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		w.Header().Set("Content-Length", strconv.Itoa(len(img.Data)))
		w.Header().Set("Content-Type", img.Type)
		w.Header().Set("ETag", strconv.Quote(hash))
		_, _ = w.Write(img.Data)
	})
}

func (s *Server) client() *http.Client {
	if s.Client != nil {
		return s.Client
	}
	return &http.Client{Timeout: 5 * time.Second}
}

func (s *Server) fetch(ctx context.Context, path, hash string, decode func([]byte) (Image, bool)) (Image, bool) {
	for _, base := range s.Upstreams() {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, BaseURL(base)+path, nil)
		if err != nil {
			continue
		}
		req.Header.Set(forwarded, "1")
		resp, err := s.client().Do(req)
		if err != nil {
			continue
		}
		b, err := io.ReadAll(io.LimitReader(resp.Body, maxArt))
		_ = resp.Body.Close()
		if err != nil || resp.StatusCode != http.StatusOK {
			continue
		}
		if img, ok := decode(b); ok && Hash(b) == hash {
			return img, true
		}
	}
	return Image{}, false
}

func BaseURL(upstream string) string {
	if strings.Contains(upstream, "://") {
		return strings.TrimRight(upstream, "/")
	}
	return "http://" + upstream
}

type Follower struct {
	Client   *http.Client
	GiveUp   time.Duration
	Retry    time.Duration
	Silence  time.Duration
	Store    *Store
	Trace    func(string)
	Upstream string
	heard    time.Time
	name     string
}

func (f *Follower) Run(ctx context.Context) error {
	f.heard = time.Now()
	for ctx.Err() == nil {
		err := f.stream(ctx)
		f.Store.Merge(f.Upstream, nil)
		if ctx.Err() != nil {
			break
		}
		if err != nil && f.Trace != nil {
			f.Trace("upstream " + f.Upstream + ": " + err.Error())
		}
		if f.GiveUp > 0 && time.Since(f.heard) >= f.GiveUp {
			if f.Trace != nil {
				f.Trace("gave up on upstream " + f.Upstream)
			}
			return nil
		}
		select {
		case <-ctx.Done():
		case <-time.After(cmp.Or(f.Retry, reconnectAfter)):
		}
	}
	return nil
}

func (f *Follower) stream(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	silence := cmp.Or(f.Silence, Silence)
	idle := time.AfterFunc(silence, cancel)
	defer idle.Stop()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, BaseURL(f.Upstream)+APIPath+"/events", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")
	client := f.Client
	if client == nil {
		client = &http.Client{}
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.Newf("feed: upstream %s", resp.Status)
	}
	if f.Trace != nil {
		f.Trace("following " + f.Upstream)
	}
	err = f.read(resp.Body, func() {
		f.heard = time.Now()
		idle.Reset(silence)
	})
	if !idle.Stop() && ctx.Err() != nil {
		return errors.Newf("feed: upstream %s went silent", f.Upstream)
	}
	return err
}

func (f *Follower) read(body io.Reader, alive func()) error {
	r := bufio.NewReaderSize(body, 1<<16)
	var typ string
	var data bytes.Buffer
	for {
		line, err := r.ReadBytes('\n')
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		alive()
		line = bytes.TrimRight(line, "\r\n")
		switch {
		case len(line) == 0:
			if data.Len() > 0 {
				f.handle(typ, data.Bytes())
			}
			typ = ""
			data.Reset()
		case bytes.HasPrefix(line, []byte("event:")):
			typ = string(bytes.TrimSpace(line[6:]))
		case bytes.HasPrefix(line, []byte("data:")):
			data.Write(bytes.TrimSpace(line[5:]))
		}
	}
}

func (f *Follower) handle(typ string, data []byte) {
	switch typ {
	case EventSnapshot:
		var snap Snapshot
		if json.Unmarshal(data, &snap) == nil {
			f.name = snap.Name
			f.Store.Merge(f.Upstream, slices.DeleteFunc(snap.Decks, func(d Deck) bool { return d.Origin != f.name }))
		}
	case EventDeck:
		var e Event
		if json.Unmarshal(data, &e) != nil || e.Deck == nil {
			return
		}
		if e.Deck.Origin == f.name {
			f.Store.MergeDeck(f.Upstream, *e.Deck)
		} else {
			f.Store.Drop(f.Upstream, e.Player)
		}
	case EventGone:
		var e Event
		if json.Unmarshal(data, &e) == nil {
			f.Store.Drop(f.Upstream, e.Player)
		}
	}
}
