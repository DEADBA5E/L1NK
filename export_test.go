package l1nk

func ClaimPacket(a *Announcer, n byte) []byte { return a.claimPacket(n) }

func NumberPacket(a *Announcer, n byte) []byte { return a.numberPacket(n) }

func KeepAlivePacket(a *Announcer, peers byte) []byte { return a.keepAlivePacket(peers) }

func NamePacket(a *Announcer) []byte { return a.namePacket() }

func StatusPacket(a *Announcer) []byte { return a.statusPacket() }

func SyncInfoPacket(a *Announcer) []byte { return a.rbSyncInfo() }
