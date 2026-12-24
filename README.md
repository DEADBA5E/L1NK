# L1NK
Pioneer Pro Link Server and Client Tools

```sh
go install github.com/DEADBA5E/L1NK/cmd/l1nk@latest

l1nk serve ~/Music                               # a music folder with a .cdb library in it
l1nk serve /Volumes/USB                          # a rekordbox USB or SD export
l1nk serve ~/Library/Pioneer/rekordbox           # the rekordbox collection
l1nk serve -mode rekordbox -watch :8791 ~/Music  # to an OMNIS-DUO, with a now-playing feed
l1nk watch -upstream auto                        # what each deck is playing, from every feed
```

Make a library with [deadbea7](https://github.com/DEADBA5E/BEA7): `deadbea7 analyze ~/Music`. L1NK only reads it. A playlist reordered in the library shows its new order when a player next opens it; new tracks and playlists show after a restart.

`l1nk serve -h` lists every source and flag.
