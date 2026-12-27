//go:build darwin || linux

// ! Package emu drives players running their own firmware in the cdj-nxs2-qemu emulator, with L1NK on their link.
package emu

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/cockroachdb/errors"
)

const (
	bootTime   = 75 * time.Second
	frame      = 16 * time.Millisecond
	hold       = 120 * time.Millisecond
	look       = 300 * time.Millisecond
	patience   = 20 * time.Second
	screenSize = 0x7fff
	settle     = 2 * time.Second
	stopTime   = 20 * time.Second
	unit       = 2
)

//go:embed screen.swift
var screenReader []byte

// ! L1NK is the flags one runs with, and how long after the player it starts.
type L1NK struct {
	After time.Duration
	Flags string
}

// ! Volumes is what a deck starts with: the library on its link, each L1NK that serves it, and a folder to put
// ! on its USB stick.
type Volumes struct {
	L1NKs []L1NK
	Link  string
	Stick string
}

// ! Emulator is a cdj-nxs2-qemu checkout that has been set up, with L1NK built for its guests.
type Emulator struct {
	App string
	dir string
}

func Open(app, dir string) (*Emulator, error) {
	if _, err := os.Stat(filepath.Join(app, "start.sh")); err != nil {
		return nil, errors.Wrap(err, "emu: not a cdj-nxs2-qemu checkout")
	}
	e := &Emulator{App: app, dir: dir}
	source := filepath.Join(dir, "screen.swift")
	if err := os.WriteFile(source, screenReader, 0o644); err != nil {
		return nil, err
	}
	var failed [2]error
	var wg sync.WaitGroup
	wg.Go(func() { failed[0] = run(exec.Command("swiftc", "-O", source, "-o", e.reader())) })
	wg.Go(func() {
		build := exec.Command("go", "build", "-o", e.l1nk(), "github.com/DEADBA5E/L1NK/cmd/l1nk")
		build.Env = append(os.Environ(), "CGO_ENABLED=0", "GOARCH=arm64", "GOOS=linux")
		failed[1] = run(build)
	})
	wg.Wait()
	return e, errors.CombineErrors(failed[0], failed[1])
}

func (e *Emulator) reader() string { return filepath.Join(e.dir, "screen") }

func (e *Emulator) l1nk() string { return filepath.Join(e.dir, "l1nk") }

func run(cmd *exec.Cmd) error {
	out, err := cmd.CombinedOutput()
	return errors.Wrapf(err, "emu: %s: %s", filepath.Base(cmd.Path), out)
}

func (e *Emulator) stick(folder, image string) error {
	python := os.Getenv("CDJ_TOOLS_PYTHON")
	if python == "" {
		python = filepath.Join(e.App, ".venv", "bin", "python")
	}
	return run(exec.Command(python, filepath.Join(e.App, "scripts", "media", "make_usb_image.py"), folder, image, "64"))
}

type Deck struct {
	Target Target
	cmd    *exec.Cmd
	dir    string
	emu    *Emulator
	exited chan struct{}
	log    string
	mark   int
	once   sync.Once
	panel  net.Conn
	qmp    *json.Decoder
	qmpc   net.Conn
	shots  int
}

func freePort() (int, error) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// ! Boot starts a player and returns once its panel and screen can be driven, before its software is up.
func (e *Emulator) Boot(target Target, v Volumes) (*Deck, error) {
	dir := filepath.Join(e.dir, target.Model)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	var ports [3]int
	for i := range ports {
		var err error
		if ports[i], err = freePort(); err != nil {
			return nil, err
		}
	}
	l1nks := []string{"-mode " + target.Mode}
	if len(v.L1NKs) > 0 {
		l1nks = nil
	}
	for _, l := range v.L1NKs {
		l1nks = append(l1nks, fmt.Sprintf("+%d %s", int(l.After.Seconds()), l.Flags))
	}
	d := &Deck{Target: target, dir: dir, emu: e, exited: make(chan struct{}), log: filepath.Join(e.App, "logs", target.Model+".log")}
	d.cmd = exec.Command(filepath.Join(e.App, "start.sh"), "--model", target.Model, "--no-app")
	d.cmd.Dir = e.App
	d.cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	d.cmd.Env = append(os.Environ(),
		"CDJ_DJLINK=1", "CDJ_GROUP=239.77.77.1:"+strconv.Itoa(ports[2]),
		"CDJ_L1NK="+e.l1nk(), "CDJ_L1NK_ARGS="+strings.Join(l1nks, ";"), "CDJ_L1NK_CATALOG="+v.Link,
		"CDJ_VM_PANEL_PORT="+strconv.Itoa(ports[0]), "CDJ_VM_QMP_PORT="+strconv.Itoa(ports[1]),
		"GUI_DISPLAY=none", "NOSOUND=1",
	)
	if v.Stick != "" {
		image := filepath.Join(dir, "stick.img")
		if err := e.stick(v.Stick, image); err != nil {
			return nil, err
		}
		d.cmd.Env = append(d.cmd.Env, "MEDIA_IMG_SRC="+image)
	}
	out, err := os.Create(filepath.Join(dir, "start.log"))
	if err != nil {
		return nil, err
	}
	defer out.Close()
	d.cmd.Stdout, d.cmd.Stderr = out, out
	if err := d.cmd.Start(); err != nil {
		return nil, errors.Wrap(err, "emu: start")
	}
	go func() { _ = d.cmd.Wait(); close(d.exited) }()
	if err := d.connect(ports[0], ports[1]); err != nil {
		d.Close()
		said, _ := os.ReadFile(out.Name())
		return nil, errors.Wrapf(err, "emu: %s: %s", target.Model, said)
	}
	return d, nil
}

func (d *Deck) dial(port int) (net.Conn, error) {
	for {
		c, err := net.Dial("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		if err == nil {
			return c, nil
		}
		select {
		case <-d.exited:
			return nil, errors.New("the emulator stopped")
		case <-time.After(look):
		}
	}
}

func (d *Deck) connect(panel, qmp int) (err error) {
	if d.panel, err = d.dial(panel); err != nil {
		return err
	}
	go func() { _, _ = io.Copy(io.Discard, d.panel) }()
	if d.qmpc, err = d.dial(qmp); err != nil {
		return err
	}
	d.qmp = json.NewDecoder(d.qmpc)
	var greeting json.RawMessage
	if err := d.qmp.Decode(&greeting); err != nil {
		return errors.Wrap(err, "emu: qmp")
	}
	return d.call("qmp_capabilities", map[string]any{})
}

func (d *Deck) Close() {
	d.once.Do(d.stop)
}

func (d *Deck) stop() {
	_ = syscall.Kill(-d.cmd.Process.Pid, syscall.SIGINT)
	select {
	case <-d.exited:
	case <-time.After(stopTime):
		_ = syscall.Kill(-d.cmd.Process.Pid, syscall.SIGKILL)
		<-d.exited
	}
}

func (d *Deck) call(command string, args map[string]any) error {
	if err := d.qmpc.SetDeadline(time.Now().Add(patience)); err != nil {
		return err
	}
	if err := json.NewEncoder(d.qmpc).Encode(map[string]any{"arguments": args, "execute": command}); err != nil {
		return errors.Wrapf(err, "emu: %s", command)
	}
	for {
		var reply struct {
			Error  *struct{ Desc string } `json:"error"`
			Return json.RawMessage        `json:"return"`
		}
		if err := d.qmp.Decode(&reply); err != nil {
			return errors.Wrapf(err, "emu: %s", command)
		}
		if reply.Error != nil {
			return errors.Newf("emu: %s: %s", command, reply.Error.Desc)
		}
		if reply.Return != nil {
			return nil
		}
	}
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (d *Deck) touch(t testing.TB, p point, button map[string]any) {
	t.Helper()
	axis := func(name string, at, size int) map[string]any {
		return map[string]any{"data": map[string]any{"axis": name, "value": at * screenSize / (size - 1)}, "type": "abs"}
	}
	events := []any{axis("x", p.x, 1280), axis("y", p.y, 800)}
	if button != nil {
		events = append(events, map[string]any{"data": button, "type": "btn"})
	}
	must(t, d.call("input-send-event", map[string]any{"events": events}))
}

func (d *Deck) drag(t testing.TB, from, to point, steps int) {
	t.Helper()
	d.mark = len(d.console(t))
	d.touch(t, from, map[string]any{"button": "left", "down": true})
	for i := 1; i <= steps; i++ {
		time.Sleep(frame)
		d.touch(t, point{x: from.x + (to.x-from.x)*i/steps, y: from.y + (to.y-from.y)*i/steps}, nil)
	}
	time.Sleep(hold)
	d.touch(t, to, map[string]any{"button": "left", "down": false})
}

func (d *Deck) click(t testing.TB, p point) {
	t.Helper()
	d.drag(t, p, p, 0)
}

// ! ScrollDown drags the list up by a little less than a screen, so rows on consecutive screens overlap.
func (d *Deck) ScrollDown(t testing.TB) {
	t.Helper()
	x, height := d.Target.rows.left+300, d.Target.rows.bottom-d.Target.rows.top
	d.drag(t, point{x: x, y: d.Target.rows.bottom - height/10}, point{x: x, y: d.Target.rows.top + height/10}, 20)
}

func (d *Deck) Press(t testing.TB, button string) {
	t.Helper()
	k, ok := d.Target.buttons[button]
	if !ok {
		t.Fatalf("%s has no %q button", d.Target.Model, button)
	}
	d.mark = len(d.console(t))
	for _, down := range []int{1, 0} {
		_, err := fmt.Fprintf(d.panel, "%d %d %d %d\n", unit, k.offset, k.bit, down)
		must(t, err)
		time.Sleep(hold)
	}
}

func (d *Deck) Screen(t testing.TB) Screen {
	t.Helper()
	d.shots++
	must(t, d.call("screendump", map[string]any{"filename": d.shot(), "format": "png"}))
	out, err := exec.Command(d.emu.reader(), d.shot()).Output()
	must(t, errors.Wrap(err, "emu: read screen"))
	var s Screen
	must(t, json.Unmarshal(out, &s))
	return s.sorted()
}

func (d *Deck) shot() string { return filepath.Join(d.dir, fmt.Sprintf("screen-%04d.png", d.shots)) }

func (d *Deck) console(t testing.TB) string {
	t.Helper()
	b, err := os.ReadFile(d.log)
	must(t, err)
	return string(b)
}

func (d *Deck) await(t testing.TB, want string, limit time.Duration, ok func(Screen) bool) Screen {
	t.Helper()
	for deadline := time.Now().Add(limit); ; time.Sleep(look) {
		s := d.Screen(t)
		if ok(s) {
			return s
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s never showed %s, but %s (%s)", d.Target.Model, want, s, d.shot())
		}
	}
}

// ! AwaitRows waits until the list's rows match, and returns their text that does.
func (d *Deck) AwaitRows(t testing.TB, re *regexp.Regexp, want string) []string {
	t.Helper()
	s := d.await(t, want+" at the top of the list", patience, func(s Screen) bool {
		rows := s.in(d.Target.rows).Matches(re)
		return len(rows) > 0 && rows[0] == want
	})
	return s.in(d.Target.rows).Matches(re)
}

// ! AwaitOrder waits for the list to show a run of consecutive rows from order, with one of them in it.
func (d *Deck) AwaitOrder(t testing.TB, re *regexp.Regexp, order []string, with string) {
	t.Helper()
	d.await(t, "its rows in order with "+with, patience, func(s Screen) bool {
		rows := s.in(d.Target.rows).Matches(re)
		if !slices.Contains(rows, with) {
			return false
		}
		at := slices.Index(order, rows[0])
		return at >= 0 && at+len(rows) <= len(order) && slices.Equal(rows, order[at:at+len(rows)])
	})
}

func (d *Deck) Rows(t testing.TB, re *regexp.Regexp) []string {
	t.Helper()
	return d.Screen(t).in(d.Target.rows).Matches(re)
}

func logged(log string, re *regexp.Regexp) (string, bool) {
	for line := range strings.Lines(log) {
		if _, event, ok := strings.Cut(strings.TrimSpace(line), "l1nk: "); ok && re.MatchString(event) {
			return event, true
		}
	}
	return "", false
}

func (d *Deck) awaitLog(t testing.TB, re *regexp.Regexp, mark int) string {
	t.Helper()
	for deadline := time.Now().Add(patience); ; time.Sleep(look) {
		log := d.console(t)
		if event, ok := logged(log[min(mark, len(log)):], re); ok {
			return event
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: L1NK never logged %s (%s)", d.Target.Model, re, d.log)
		}
	}
}

// ! AwaitLog waits for L1NK to log a line that matches since the last tap, press or scroll.
func (d *Deck) AwaitLog(t testing.TB, re *regexp.Regexp) string {
	t.Helper()
	return d.awaitLog(t, re, d.mark)
}

// ! Log waits for L1NK to have logged a line that matches since the deck booted.
func (d *Deck) Log(t testing.TB, re *regexp.Regexp) string {
	t.Helper()
	return d.awaitLog(t, re, 0)
}

// ! Load presses the rotary selector until the deck asks for the cues of the track it is on, as the first press may only
// ! move to the list, and then waits for the deck to show text about it.
func (d *Deck) Load(t testing.TB, shows string) {
	t.Helper()
	mark := len(d.console(t))
	var acted time.Time
	d.await(t, shows+" of a loaded track", patience, func(s Screen) bool {
		if _, asked := logged(d.console(t)[mark:], regexp.MustCompile(`^db 2b04 `)); asked {
			return s.Has(shows)
		}
		if time.Since(acted) >= settle {
			d.Press(t, "push")
			acted = time.Now()
		}
		return false
	})
}

func (d *Deck) tap(t testing.TB, label string, a area) {
	t.Helper()
	s := d.await(t, label, patience, func(s Screen) bool { return s.in(a).Has(label) })
	at, _ := s.in(a).find(label)
	d.click(t, point{x: at.X, y: at.Y})
}

// ! Open taps a row of the list until the list shows what it leads to, as a first tap may only select it. A deck
// ! previews a list's first row, so AwaitLog still looks back to when the category opened.
func (d *Deck) Open(t testing.TB, label, shows string) {
	t.Helper()
	mark := d.mark
	var acted time.Time
	d.await(t, shows+" in "+label, patience, func(s Screen) bool {
		s = s.in(d.Target.rows)
		if s.Has(shows) {
			return true
		}
		if at, ok := s.find(label); ok && time.Since(acted) >= settle {
			d.click(t, point{x: at.X, y: at.Y})
			acted = time.Now()
		}
		return false
	})
	d.mark = mark
}

// ! AwaitText waits for the list to show text.
func (d *Deck) AwaitText(t testing.TB, text string) {
	t.Helper()
	d.await(t, text+" in the list", patience, func(s Screen) bool { return s.in(d.Target.rows).Has(text) })
}

// ! Category opens a category, scrolling the sidebar down and then back up to find it.
func (d *Deck) Category(t testing.TB, label string) {
	t.Helper()
	bar := d.Target.sidebar
	x, low, high := (bar.left+bar.right)/2, bar.bottom-(bar.bottom-bar.top)/8, bar.top+(bar.bottom-bar.top)/8
	from, to := low, high
	var last string
	d.await(t, label+" in the sidebar", bootTime, func(s Screen) bool {
		in := s.in(bar)
		if at, ok := in.find(label); ok {
			d.click(t, point{x: at.X, y: at.Y})
			return true
		}
		if len(in) == 0 {
			return false
		}
		if in.String() == last {
			from, to = to, from
		}
		last = in.String()
		d.drag(t, point{x: x, y: from}, point{x: x, y: to}, 20)
		time.Sleep(settle / 4)
		return false
	})
}

func (d *Deck) Column(t testing.TB, label string) {
	t.Helper()
	d.tap(t, label, d.Target.headers)
}

func (d *Deck) toSources(t testing.TB, s Screen) {
	t.Helper()
	if d.Target.home == (point{}) {
		d.Press(t, "source")
		return
	}
	at := d.Target.home
	if s.Has("UTILITY") {
		tile, _ := s.find("SOURCE")
		at = point{x: tile.X, y: tile.Y}
	}
	d.click(t, at)
}

// ! Sources goes to the list of sources.
func (d *Deck) Sources(t testing.TB) Screen {
	t.Helper()
	var acted time.Time
	return d.await(t, "its sources", bootTime, func(s Screen) bool {
		if s.Has("SOURCE") && !s.Has("UTILITY") {
			return true
		}
		if len(s) > 0 && time.Since(acted) >= settle {
			d.toSources(t, s)
			acted = time.Now()
		}
		return false
	})
}

// ! Source opens a source by name, waiting for the deck to boot and find it.
func (d *Deck) Source(t testing.TB, name string) {
	t.Helper()
	var acted time.Time
	chosen := false
	d.await(t, name+" open", bootTime, func(s Screen) bool {
		listing := s.Has("SOURCE") && !s.Has("UTILITY")
		switch at, found := s.find(name); {
		case chosen && !listing && !s.Has("UTILITY") && len(s.in(d.Target.sidebar)) > 0:
			return true
		case s.Has("permit mobile connection") && time.Since(acted) >= settle/2:
			d.Press(t, "push")
		case len(s) == 0 || time.Since(acted) < settle:
			return false
		case listing && chosen && s.Has("USB STOP") && s.Has("Local"):
			at, _ := s.find("Local")
			d.click(t, point{x: at.X, y: at.Y})
		case listing && found:
			d.click(t, point{x: at.X, y: at.Y})
			chosen = true
		case !listing:
			d.toSources(t, s)
		default:
			return false
		}
		acted = time.Now()
		return false
	})
}
