package l1nk_test

import (
	"net"
	"testing"
	"time"

	"github.com/DEADBA5E/L1NK"
)

func keepAlive(model string, number, deviceType byte, mac [6]byte) []byte {
	payload := make([]byte, 54)
	copy(payload, "Qspt1WmJOL")
	payload[10] = 6
	copy(payload[12:], model)
	payload[36] = number
	copy(payload[38:], mac[:])
	payload[52] = deviceType
	return payload
}

func loopback(t *testing.T) *net.UDPConn {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	return conn
}

func announce(t *testing.T, conn *net.UDPConn, discovery *l1nk.Discovery, payload []byte) l1nk.Device {
	t.Helper()
	if _, err := conn.WriteToUDP(payload, conn.LocalAddr().(*net.UDPAddr)); err != nil {
		t.Fatal(err)
	}
	device, err := discovery.Read(conn)
	if err != nil {
		t.Fatal(err)
	}
	return device
}

func numbers(devices []l1nk.Device) []byte {
	var numbers []byte
	for _, device := range devices {
		numbers = append(numbers, device.Number)
	}
	return numbers
}

func TestDiscovery(t *testing.T) {
	t.Run("KeepAlive", func(t *testing.T) {
		for _, model := range []string{"CDJ-3000", "CDJ-2000nexus"} {
			t.Run(model, func(t *testing.T) {
				conn := loopback(t)
				var discovery l1nk.Discovery
				mac := [6]byte{2, 0, 0, 0, 1, 2}
				ignored := keepAlive(model, 1, 1, mac)
				ignored[10] = 0
				if _, err := conn.WriteToUDP(ignored, conn.LocalAddr().(*net.UDPAddr)); err != nil {
					t.Fatal(err)
				}
				for number := byte(1); number <= 2; number++ {
					device := announce(t, conn, &discovery, keepAlive(model, number, 1, mac))
					if device.Number != number || device.Model != model || device.MAC != mac || device.Kind != l1nk.Player || !device.Address.IsLoopback() {
						t.Fatalf("unexpected device %+v", device)
					}
					devices := discovery.Devices()
					if len(devices) != 1 || devices[0] != device {
						t.Fatalf("unexpected devices %+v", devices)
					}
				}
			})
		}
	})
	t.Run("Kind", func(t *testing.T) {
		for _, tc := range []struct {
			deviceType byte
			kind       l1nk.Kind
			name       string
			number     byte
		}{
			{deviceType: 1, kind: l1nk.Player, name: "player", number: 4},
			{deviceType: 2, kind: l1nk.Mixer, name: "mixer", number: 0x21},
			{deviceType: 3, kind: l1nk.Mixer, name: "djm-v10", number: 0x21},
			{deviceType: 4, kind: l1nk.Computer, name: "rekordbox", number: 0x11},
			{deviceType: 1, kind: l1nk.Computer, name: "computer-number", number: 0x12},
			{deviceType: 1, kind: l1nk.Unknown, name: "unknown", number: 9},
		} {
			t.Run(tc.name, func(t *testing.T) {
				conn := loopback(t)
				var discovery l1nk.Discovery
				device := announce(t, conn, &discovery, keepAlive(tc.name, tc.number, tc.deviceType, [6]byte{2}))
				if device.Kind != tc.kind {
					t.Fatalf("kind %v, want %v", device.Kind, tc.kind)
				}
				if players := discovery.Players(); (len(players) == 1) != (tc.kind == l1nk.Player) {
					t.Fatalf("players %+v", players)
				}
			})
		}
	})
	t.Run("Devices", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			test func(*testing.T)
		}{
			{name: "expire", test: testExpire},
			{name: "order", test: testOrder},
			{name: "replace", test: testReplace},
		} {
			t.Run(tc.name, func(t *testing.T) { tc.test(t) })
		}
	})
}

func testExpire(t *testing.T) {
	conn := loopback(t)
	now := time.Unix(1000, 0)
	discovery := l1nk.Discovery{Clock: func() time.Time { return now }}
	announce(t, conn, &discovery, keepAlive("CDJ-3000", 1, 1, [6]byte{2, 1}))
	now = now.Add(5 * time.Second)
	announce(t, conn, &discovery, keepAlive("CDJ-3000", 2, 1, [6]byte{2, 2}))
	now = now.Add(l1nk.DeviceTimeout - time.Second)
	if got := numbers(discovery.Devices()); len(got) != 1 || got[0] != 2 {
		t.Fatalf("devices %v, want [2]", got)
	}
	now = now.Add(time.Second)
	if got := discovery.Devices(); len(got) != 0 {
		t.Fatalf("devices %+v, want none", got)
	}
}

func testOrder(t *testing.T) {
	conn := loopback(t)
	var discovery l1nk.Discovery
	for _, number := range []byte{4, 0x21, 1, 3, 2} {
		announce(t, conn, &discovery, keepAlive("CDJ-3000", number, 1, [6]byte{2, number}))
	}
	for range 3 {
		if got := numbers(discovery.Devices()); string(got) != string([]byte{1, 2, 3, 4, 0x21}) {
			t.Fatalf("numbers %v", got)
		}
	}
}

func testReplace(t *testing.T) {
	conn := loopback(t)
	var discovery l1nk.Discovery
	announce(t, conn, &discovery, keepAlive("CDJ-3000", 3, 1, [6]byte{2, 1}))
	announce(t, conn, &discovery, keepAlive("DJM-V10", 3, 2, [6]byte{2, 2}))
	replacement := announce(t, conn, &discovery, keepAlive("CDJ-3000", 3, 1, [6]byte{2, 3}))
	devices := discovery.Devices()
	if len(devices) != 2 || discovery.Players()[0] != replacement {
		t.Fatalf("devices %+v", devices)
	}
}
