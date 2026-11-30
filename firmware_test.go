//go:build darwin || linux

package l1nk_test

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/DEADBA5E/L1NK"
	"github.com/cockroachdb/errors"
	"golang.org/x/sys/unix"
)

func slotSetting(root string, slot int, key string) (string, error) {
	path := filepath.Join(root, fmt.Sprintf("instance-%d", slot), "settings.txt")
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	for line := range strings.Lines(string(data)) {
		if value, ok := strings.CutPrefix(strings.TrimSpace(line), key+"="); ok {
			return value, nil
		}
	}
	return "", errors.Newf("%s missing in %s", key, path)
}

func TestFirmwareDiscovery(t *testing.T) {
	app := os.Getenv("L1NK_EMULATOR")
	if app == "" {
		t.Skip("set L1NK_EMULATOR and L1NK_SLOT_DIR for emulator tests")
	}
	root := os.Getenv("L1NK_SLOT_DIR")
	t.Run("Discovery", func(t *testing.T) {
		for i, version := range []string{"3.22", "3.30"} {
			t.Run(version, func(t *testing.T) { testFirmware(t, app, root, i+3, version) })
		}
	})
}

func testFirmware(t *testing.T, app, root string, slot int, version string) {
	release, err := slotSetting(root, slot, "firmware_release")
	if err != nil || release != version {
		t.Fatalf("slot %d firmware %q, want %s (read error %v)", slot, release, version, err)
	}
	listen := net.ListenConfig{}
	host := os.Getenv("L1NK_DISCOVERY_ADDRESS")
	if host != "" {
		listen.Control = func(_, _ string, raw syscall.RawConn) error {
			var sockErr error
			err := raw.Control(func(fd uintptr) { sockErr = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_REUSEADDR, 1) })
			if err != nil {
				return err
			}
			return sockErr
		}
	}
	packet, err := listen.ListenPacket(context.Background(), "udp4", net.JoinHostPort(host, strconv.Itoa(l1nk.DiscoveryPort)))
	if err != nil {
		t.Fatal(err)
	}
	conn := packet.(*net.UDPConn)
	defer conn.Close()
	if err := conn.SetReadDeadline(time.Now().Add(100 * time.Second)); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(app, "--instance", strconv.Itoa(slot), "--headless", "--ephemeral")
	var log bytes.Buffer
	cmd.Stderr = &log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		_ = conn.Close()
		close(exited)
	}()
	defer func() {
		_ = cmd.Process.Signal(os.Interrupt)
		select {
		case <-exited:
		case <-time.After(10 * time.Second):
			_ = cmd.Process.Kill()
			<-exited
		}
		if t.Failed() {
			t.Log(log.String())
		}
	}()

	ephemeral := slot + 4
	var discovery l1nk.Discovery
	var first l1nk.Device
	var mac string
	var macErr error
	for {
		device, err := discovery.Read(conn)
		if err != nil {
			t.Fatalf("%v (mac of slot %d: %q, %v)", err, ephemeral, mac, macErr)
		}
		if mac == "" {
			mac, macErr = slotSetting(root, ephemeral, "mac")
		}
		if mac == "" || !strings.EqualFold(net.HardwareAddr(device.MAC[:]).String(), mac) {
			continue
		}
		if device.Model != "CDJ-3000" || device.Number < 1 || device.Number > 6 {
			t.Fatalf("unexpected player %+v", device)
		}
		if first.Model == "" {
			first = device
			continue
		}
		if first != device || len(discovery.Devices()) != 1 {
			t.Fatalf("after repeat announcement: %+v", discovery.Devices())
		}
		t.Logf("twice discovered player %d (%s) at %s", device.Number, mac, device.Address)
		break
	}
}
