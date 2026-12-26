# L1NK

Plays your music library on Pioneer CDJs over the network, with no USB stick and no rekordbox. It also shows what every deck is playing.

![A music library served by l1nk to two CDJs, which report what they play to a now-playing feed](doc/link.svg)

## Motivation

CDJs can load tracks from a computer on the same network, but normally only from rekordbox. L1NK speaks the same protocol, Pro DJ Link, so any computer can serve a music folder, a USB drive or a rekordbox collection. Apps and visuals can also follow the decks live.

## How it works

```sh
go install github.com/DEADBA5E/L1NK/cmd/l1nk@latest

l1nk serve ~/Music                               # a music folder with a .cdb library in it
l1nk serve /Volumes/USB                          # a rekordbox USB or SD export
l1nk serve ~/Library/Pioneer/rekordbox           # the rekordbox collection
l1nk serve -mode rekordbox -watch :8791 ~/Music  # to an OMNIS-DUO, with a now-playing feed
l1nk watch -upstream auto                        # what each deck is playing, from every feed
```

Make a `.cdb` library with [deadbea7](https://github.com/DEADBA5E/BEA7): `deadbea7 analyze ~/Music`.

1. **Say hello.** L1NK announces itself on the network the way a CDJ does. The players then list it as a LINK source, or as WLAN when two computers are on LINK already.
2. **Browse.** When a DJ opens it, the player asks L1NK for playlists, tracks and covers. L1NK looks them up in your library, which it only reads.
3. **Load.** The player asks for the track's beat grid, cues and waveforms, then reads the audio file over the network a piece at a time.
4. **Watch.** Players keep reporting their track, tempo and play state. With `-watch`, L1NK turns that into JSON and live events that a web page can use.

A playlist you reorder shows its new order when a player next opens it. New tracks and playlists show after a restart. `l1nk serve -h` lists every source and flag.

## Development

```sh
go install tool     # god: checks, tests and reviews
god hooks install
god vet
god test
```

## License

[MIT](LICENSE)
