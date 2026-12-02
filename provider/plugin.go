package provider

import (
	"context"
	"os"
	"os/exec"
	"time"

	"github.com/DEADBA5E/L1NK/provider/pb"
	"github.com/cockroachdb/errors"
	"github.com/hashicorp/go-hclog"
	goplugin "github.com/hashicorp/go-plugin"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	ProtocolVersion = 1
	maxMessage      = 64 << 20
	pluginName      = "provider"
)

var Handshake = goplugin.HandshakeConfig{
	MagicCookieKey:   "L1NK_PROVIDER",
	MagicCookieValue: "4c314e4b-provider",
	ProtocolVersion:  ProtocolVersion,
}

type grpcPlugin struct {
	goplugin.NetRPCUnsupportedPlugin
	impl Provider
}

func (p *grpcPlugin) GRPCServer(_ *goplugin.GRPCBroker, s *grpc.Server) error {
	pb.RegisterProviderServer(s, &server{impl: p.impl})
	return nil
}

func (*grpcPlugin) GRPCClient(_ context.Context, _ *goplugin.GRPCBroker, c *grpc.ClientConn) (any, error) {
	return pb.NewProviderClient(c), nil
}

func Serve(p Provider) {
	go exitWithParent(os.Getppid())
	goplugin.Serve(&goplugin.ServeConfig{
		GRPCServer:      goplugin.DefaultGRPCServer,
		HandshakeConfig: Handshake,
		Plugins:         goplugin.PluginSet{pluginName: &grpcPlugin{impl: p}},
	})
}

func Plugged() bool {
	return os.Getenv(Handshake.MagicCookieKey) == Handshake.MagicCookieValue
}

func exitWithParent(ppid int) {
	for range time.Tick(time.Second) {
		if os.Getppid() != ppid {
			os.Exit(1)
		}
	}
}

type server struct {
	pb.UnimplementedProviderServer
	impl Provider
}

func toStatus(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return status.FromContextError(ctx.Err()).Err()
	}
	return status.Error(codes.Unknown, err.Error())
}

func (s *server) Info(ctx context.Context, _ *pb.InfoRequest) (*pb.InfoResponse, error) {
	i, err := s.impl.Info(ctx)
	if err != nil {
		return nil, toStatus(ctx, err)
	}
	return &pb.InfoResponse{Name: i.Name, Version: i.Version}, nil
}

func (s *server) Playlists(ctx context.Context, _ *pb.PlaylistsRequest) (*pb.PlaylistsResponse, error) {
	ps, err := s.impl.Playlists(ctx)
	if err != nil {
		return nil, toStatus(ctx, err)
	}
	out := &pb.PlaylistsResponse{}
	for _, p := range ps {
		out.Playlists = append(out.Playlists, &pb.Playlist{CreatedUnix: unix(p.Created), Id: p.ID, Name: p.Name, Tracks: int32(p.Tracks), UpdatedUnix: unix(p.Updated)})
	}
	return out, nil
}

func (s *server) Tracks(ctx context.Context, r *pb.TracksRequest) (*pb.TracksResponse, error) {
	ts, err := s.impl.Tracks(ctx, r.GetPlaylistId())
	if err != nil {
		return nil, toStatus(ctx, err)
	}
	out := &pb.TracksResponse{}
	for _, t := range ts {
		out.Tracks = append(out.Tracks, &pb.Track{
			Album: t.Album, Artist: t.Artist, Artwork: t.Artwork, DurationMs: t.Duration.Milliseconds(), Id: t.ID, Isrc: t.ISRC,
			Label: t.Label, Number: int32(t.Number), Title: t.Title, Year: int32(t.Year),
		})
	}
	return out, nil
}

func (s *server) Fetch(ctx context.Context, r *pb.FetchRequest) (*pb.FetchResponse, error) {
	f, err := s.impl.Fetch(ctx, r.GetTrackId(), r.GetDir())
	if err != nil {
		return nil, toStatus(ctx, err)
	}
	return &pb.FetchResponse{File: f}, nil
}

func unix(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}

func fromUnix(s int64) time.Time {
	if s == 0 {
		return time.Time{}
	}
	return time.Unix(s, 0).UTC()
}

type client struct {
	c    *goplugin.Client
	path string
	rpc  pb.ProviderClient
}

func Open(name string) (Provider, error) {
	path, err := Find(name)
	if err != nil {
		return nil, err
	}
	return Start(path)
}

func Start(path string) (Provider, error) {
	c := goplugin.NewClient(&goplugin.ClientConfig{
		AllowedProtocols: []goplugin.Protocol{goplugin.ProtocolGRPC},
		Cmd:              exec.Command(path),
		GRPCDialOptions:  []grpc.DialOption{grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(maxMessage))},
		HandshakeConfig:  Handshake,
		Logger:           hclog.New(&hclog.LoggerOptions{Level: hclog.Warn, Name: "provider", Output: os.Stderr}),
		Plugins:          goplugin.PluginSet{pluginName: &grpcPlugin{}},
		SyncStderr:       os.Stderr,
	})
	proto, err := c.Client()
	if err != nil {
		c.Kill()
		return nil, errors.Wrapf(err, "provider: start %s", path)
	}
	raw, err := proto.Dispense(pluginName)
	if err != nil {
		c.Kill()
		return nil, errors.Wrapf(err, "provider: %s", path)
	}
	return &client{c: c, path: path, rpc: raw.(pb.ProviderClient)}, nil
}

func (c *client) wrap(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if s, ok := status.FromError(err); ok {
		return errors.Newf("%s: %s", c.path, s.Message())
	}
	return errors.Wrap(err, c.path)
}

func (c *client) Close() error {
	c.c.Kill()
	return nil
}

func (c *client) Info(ctx context.Context) (Info, error) {
	r, err := c.rpc.Info(ctx, &pb.InfoRequest{})
	if err != nil {
		return Info{}, c.wrap(ctx, err)
	}
	return Info{Name: r.GetName(), Version: r.GetVersion()}, nil
}

func (c *client) Playlists(ctx context.Context) ([]Playlist, error) {
	r, err := c.rpc.Playlists(ctx, &pb.PlaylistsRequest{})
	if err != nil {
		return nil, c.wrap(ctx, err)
	}
	var out []Playlist
	for _, p := range r.GetPlaylists() {
		out = append(out, Playlist{Created: fromUnix(p.GetCreatedUnix()), ID: p.GetId(), Name: p.GetName(), Tracks: int(p.GetTracks()), Updated: fromUnix(p.GetUpdatedUnix())})
	}
	return out, nil
}

func (c *client) Tracks(ctx context.Context, playlistID string) ([]Track, error) {
	r, err := c.rpc.Tracks(ctx, &pb.TracksRequest{PlaylistId: playlistID})
	if err != nil {
		return nil, c.wrap(ctx, err)
	}
	var out []Track
	for _, t := range r.GetTracks() {
		out = append(out, Track{
			Album: t.GetAlbum(), Artist: t.GetArtist(), Artwork: t.GetArtwork(), Duration: time.Duration(t.GetDurationMs()) * time.Millisecond,
			ID: t.GetId(), ISRC: t.GetIsrc(), Label: t.GetLabel(), Number: int(t.GetNumber()), Title: t.GetTitle(), Year: int(t.GetYear()),
		})
	}
	return out, nil
}

func (c *client) Fetch(ctx context.Context, trackID, dir string) (string, error) {
	r, err := c.rpc.Fetch(ctx, &pb.FetchRequest{Dir: dir, TrackId: trackID})
	if err != nil {
		return "", c.wrap(ctx, err)
	}
	if _, err := Within(dir, r.GetFile()); err != nil {
		return "", err
	}
	return r.GetFile(), nil
}
