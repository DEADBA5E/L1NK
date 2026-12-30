# L1NK

Plays your music library on Pioneer CDJs over the network, with no USB stick and no rekordbox. It also shows what every deck is playing.

![A music library served by l1nk to two CDJs, which report what they play to a now-playing feed](doc/link.svg)

## Motivation

CDJs can load tracks from a computer on the same network, but normally only from rekordbox. L1NK speaks the same protocol, Pro DJ Link, so any computer can serve a music folder, a USB drive or a rekordbox collection. Apps and visuals can also follow the decks live.

## How it works

```sh
go install github.com/DEADBA5E/L1NK/cmd/l1nk@latest

l1nk serve ~/Music                               # a music folder with a .cdb library in it
l1nk serve ~/Music/House                         # only part of it
l1nk serve /Volumes/USB                          # a USB or SD drive for players
l1nk serve ~/Library/Pioneer/rekordbox           # the rekordbox collection
l1nk serve -mode rekordbox -watch :8791 ~/Music  # to an OMNIS-DUO, with a now-playing feed
l1nk watch -upstream auto                        # what each deck is playing, from every feed
l1nk watch -link                                 # the same, joined to the link with no library
l1nk play -playlist House -around 16 ~/Music      # try visuals without players: beats and cue points, no sound
```

Make a `.cdb` library with [deadbea7](https://github.com/DEADBA5E/BEA7): `deadbea7 analyze ~/Music`.

1. **Say hello.** L1NK announces itself on the network the way a CDJ does. The players then list it as a LINK source, or as WLAN when two computers are on LINK already.
2. **Browse.** When a DJ opens it, the player asks L1NK for playlists, tracks and covers. L1NK looks them up in your library, which it only reads.
3. **Load.** The player asks for the track's beat grid, cues and waveforms, then reads the audio file over the network a piece at a time.
4. **Watch.** Players keep reporting their track, tempo, beat and play state. With `-watch`, L1NK turns that, and the cue points of the tracks, into JSON and live events that a web page can use. Open http://localhost:8791/play on the same computer for [V1Z](https://github.com/DEADBA5E/V1Z) visuals that follow the decks.

A playlist you reorder shows its new order when a player next opens it. New tracks and playlists show after a restart. `l1nk serve -h` lists every source and flag.

A track shows the tempo and key of its analysis, or those in its tags where it has none. [deadsync](https://github.com/DEADBA5E/SYNC) puts the same library on a USB drive.

Players differ in how L1NK joins them. These are tested on the players' own firmware:

| Player | `-mode` | Device numbers |
| --- | --- | --- |
| CDJ-3000, firmware 3.22 and 3.30 | `cdj` | 17, 18 and 41 to 44 |
| OMNIS-DUO, firmware 1.23 and 2.00 | `rekordbox` | 41 to 44 |

## DEADL1NK (Android)

`android/` builds DEADL1NK, the Android version of L1NK's `watch -link`: a phone on the Pro DJ Link network that shows every deck — player number, track title and artist, cover art, tempo, beat, play state and on air — in portrait and landscape, with no keyboard anywhere. It reads the decks with [prodjlink](https://github.com/DEADBA5E/deadsh0w) (the Rust crate, pinned in `android/deadsh0w-commit`), not this repo's Go: no Go runtime on the phone.

```sh
sh android/build.sh   # target/android/DEADL1NK.apk (arm64)
sh test.sh            # the gate: Go tests, the Rust deck tests, and the APK
```

It joins and reads only: nothing is ever sent that controls a deck. L1NK's *serving* features (a library from a folder or a USB drive, a rekordbox export, a `.cdb` library) are not in prodjlink's write half yet; each is a queued job on deadsh0w to add it to the crate.

## Development

```sh
go install tool     # god: checks, tests and reviews
god hooks install
god vet
god test
```

`god test -short` is fast and needs nothing else. The tests in `internal/emu` are slow: they browse L1NK on the players' own firmware. They need a Mac and a checkout of [cdj-nxs2-qemu](https://github.com/DEADBA5E/cdj-nxs2-qemu) with the `cdj3000v322`, `cdj3000v330`, `omnisduo` and `omnisduov123` firmware installed there or in `CDJ_ROOT`, and skip without it:

```sh
CDJ_EMULATOR=~/src/cdj-nxs2-qemu go test ./internal/emu -timeout 30m
```

## License

[MIT](LICENSE)
