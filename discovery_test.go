package l1nk_test

import (
	"net"
	"testing"
	"time"

	"github.com/DEADBA5E/L1NK"
)

func TestDiscovery(t *testing.T) {
	t.Run("KeepAlive", func(t *testing.T) {
		for _, model := range []string{"CDJ-3000", "CDJ-2000nexus"} {
			t.Run(model, func(t *testing.T) {
				conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
				if err != nil {
					t.Fatal(err)
				}
				defer conn.Close()
				if err := conn.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
					t.Fatal(err)
				}
				payload := make([]byte, 54)
				copy(payload, "Qspt1WmJOL")
				copy(payload[12:], model)
				payload[36] = 99
				mac := [6]byte{2, 0, 0, 0, 1, 2}
				copy(payload[38:], mac[:])
				var discovery l1nk.Discovery
				addr := conn.LocalAddr().(*net.UDPAddr)
				if _, err := conn.WriteToUDP(payload, addr); err != nil {
					t.Fatal(err)
				}
				payload[10] = 6
				for number := byte(1); number <= 2; number++ {
					payload[36] = number
					if _, err := conn.WriteToUDP(payload, addr); err != nil {
						t.Fatal(err)
					}
					device, err := discovery.Read(conn)
					if err != nil {
						t.Fatal(err)
					}
					if device.Number != number || device.Model != model || device.MAC != mac || !device.Address.IsLoopback() {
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
}
