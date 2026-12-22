package nowplaying

import (
	"context"
	"net"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	l1nk "github.com/DEADBA5E/L1NK"
	"github.com/cockroachdb/errors"
)

const (
	Auto        = "auto"
	BrowseEvery = time.Minute
)

type Watcher struct {
	Addr      string
	Advertise bool
	Art       *Art
	Follow    []string
	Interface string
	Link      string
	Ports     []int
	Resolver  *Resolver
	Store     *Store
	Trace     func(string)
	Version   string
	following map[string]follower
	mu        sync.Mutex
}

func NewWatcher(name string, device byte, trace func(string)) *Watcher {
	art := &Art{}
	r := &Resolver{Art: art, Device: device, Trace: trace}
	return &Watcher{Art: art, Resolver: r, Store: &Store{Lookup: r, Name: name, Trace: trace}, Trace: trace}
}

func (w *Watcher) trace(event string) {
	if w.Trace != nil {
		w.Trace(event)
	}
}

func (w *Watcher) Run(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer w.Resolver.Close()
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", w.Addr)
	if err != nil {
		return errors.Wrap(err, "nowplaying: listen")
	}
	api := &Server{Art: w.Art, Store: w.Store, Upstreams: w.upstreams}
	srv := &http.Server{BaseContext: func(net.Listener) context.Context { return ctx }, Handler: api.Handler(), ReadHeaderTimeout: 5 * time.Second}
	errs := make(chan error, 4)
	go func() { errs <- w.Store.Run(ctx) }()
	go func() {
		err := (&l1nk.Monitor{Observer: w.Store}).Listen(ctx, w.Link, w.Ports...)
		if err != nil {
			cancel()
		}
		errs <- err
	}()
	go func() {
		if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
			cancel()
			errs <- err
			return
		}
		errs <- nil
	}()
	go func() {
		<-ctx.Done()
		shutdown, done := context.WithTimeout(context.Background(), time.Second)
		defer done()
		if err := srv.Shutdown(shutdown); err != nil {
			_ = srv.Close()
		}
		errs <- nil
	}()
	port := ln.Addr().(*net.TCPAddr).Port
	w.trace("watching the link; feed on http://" + ln.Addr().String() + APIPath + "/decks")
	ifaces := w.ifaces()
	for _, up := range w.Follow {
		if up != Auto {
			w.follow(ctx, up, up)
		}
	}
	if slices.Contains(w.Follow, Auto) {
		go w.browse(ctx, ifaces)
	}
	if w.Advertise {
		stop, err := Advertise(w.Store.Name, w.Version, port, ifaces)
		if err != nil {
			w.trace(err.Error())
		} else {
			defer stop()
			w.trace("advertising " + Service + " as " + w.Store.Name + " on port " + strconv.Itoa(port))
		}
	}
	var first error
	for range 4 {
		if err := <-errs; err != nil && first == nil {
			first = err
		}
	}
	return first
}

func (w *Watcher) ifaces() []net.Interface {
	if w.Interface == "" {
		return nil
	}
	iface, err := net.InterfaceByName(w.Interface)
	if err != nil {
		w.trace("nowplaying: " + err.Error())
		return nil
	}
	return []net.Interface{*iface}
}

type follower struct {
	addr   string
	cancel context.CancelFunc
}

func (w *Watcher) browse(ctx context.Context, ifaces []net.Interface) {
	for ctx.Err() == nil {
		round, cancel := context.WithTimeout(ctx, BrowseEvery)
		err := Browse(round, ifaces, func(p Peer) {
			if p.Role == Role && p.Name != w.Store.Name {
				w.follow(ctx, p.Name, p.Addr)
			}
		})
		<-round.Done()
		cancel()
		if err != nil {
			w.trace(err.Error())
		}
	}
}

func (w *Watcher) follow(ctx context.Context, key, addr string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.following == nil {
		w.following = map[string]follower{}
	}
	old, ok := w.following[key]
	if ok && old.addr == addr {
		return
	}
	if ok {
		old.cancel()
		w.trace("upstream " + key + " moved from " + old.addr + " to " + addr)
	}
	fctx, cancel := context.WithCancel(ctx)
	w.following[key] = follower{addr: addr, cancel: cancel}
	go func() { _ = (&Follower{Store: w.Store, Trace: w.Trace, Upstream: addr}).Run(fctx) }()
}

func (w *Watcher) upstreams() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]string, 0, len(w.following))
	for _, f := range w.following {
		out = append(out, f.addr)
	}
	slices.Sort(out)
	return out
}
