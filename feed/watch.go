package feed

import (
	"cmp"
	"context"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"sync"
	"time"

	l1nk "github.com/DEADBA5E/L1NK"
	"github.com/DEADBA5E/L1NK/internal/nic"
	"github.com/cockroachdb/errors"
)

const (
	Auto        = "auto"
	BrowseEvery = time.Minute
)

var visuals = &url.URL{Host: "deadv1z.com", Scheme: "https"}

type Watcher struct {
	Addr      string
	Advertise bool
	Art       *Art
	Follow    []string
	Interface string
	Join      *l1nk.Config
	Link      string
	Ports     []int
	Resolver  *Resolver
	Store     *Store
	Trace     func(string)
	Version   string
	following map[string]bool
	giveUp    time.Duration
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
		return errors.Wrap(err, "feed: listen")
	}
	api := &Server{Art: w.Art, Store: w.Store, Trace: w.Trace, Upstreams: w.upstreams, Web: visuals}
	srv := &http.Server{BaseContext: func(net.Listener) context.Context { return ctx }, Handler: api.Handler(), ReadHeaderTimeout: 5 * time.Second}
	ports := w.Ports
	if len(ports) == 0 && w.Join != nil {
		ports = []int{l1nk.BeatPort}
	}
	errs := make(chan error, 5)
	go func() { errs <- w.Store.Run(ctx) }()
	go func() {
		err := (&l1nk.Monitor{Observer: w.Store}).Listen(ctx, w.Link, ports...)
		if err != nil {
			cancel()
		}
		errs <- err
	}()
	workers := 4
	if w.Join != nil {
		join := *w.Join
		join.Observer = w.Store
		if join.Name == "" {
			join.Name = w.Store.Name
		}
		if join.Trace == nil {
			join.Trace = w.Trace
		}
		workers++
		go func() {
			err := l1nk.Listen(ctx, join)
			if err != nil {
				cancel()
			}
			errs <- err
		}()
	}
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
			w.follow(ctx, up, 0)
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
	for range workers {
		if err := <-errs; err != nil && first == nil {
			first = err
		}
	}
	return first
}

func (w *Watcher) ifaces() []net.Interface {
	if w.Interface == "" {
		return nic.Multicast()
	}
	iface, err := nic.ByName(w.Interface)
	if err != nil {
		w.trace("feed: " + err.Error())
		return nil
	}
	return []net.Interface{*iface}
}

func (w *Watcher) browse(ctx context.Context, ifaces []net.Interface) {
	for ctx.Err() == nil {
		round, cancel := context.WithTimeout(ctx, BrowseEvery)
		err := Browse(round, ifaces, func(p Peer) {
			if p.Role == Role && p.Name != w.Store.Name {
				w.follow(ctx, p.Addr, cmp.Or(w.giveUp, BrowseEvery))
			}
		})
		<-round.Done()
		cancel()
		if err != nil {
			w.trace(err.Error())
		}
	}
}

func (w *Watcher) follow(ctx context.Context, addr string, giveUp time.Duration) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.following == nil {
		w.following = map[string]bool{}
	}
	if w.following[addr] {
		return
	}
	w.following[addr] = true
	go func() {
		_ = (&Follower{GiveUp: giveUp, Store: w.Store, Trace: w.Trace, Upstream: addr}).Run(ctx)
		w.mu.Lock()
		defer w.mu.Unlock()
		delete(w.following, addr)
	}()
}

func (w *Watcher) upstreams() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]string, 0, len(w.following))
	for addr := range w.following {
		out = append(out, addr)
	}
	slices.Sort(out)
	return out
}
