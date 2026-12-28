package command

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/DEADBA5E/CDB/cli"
)

type tool struct {
	err io.Writer
	in  io.Reader
	out io.Writer
}

func New(stdout, stderr io.Writer) cli.Tool {
	t := tool{err: stderr, in: os.Stdin, out: stdout}
	return cli.Tool{
		About:    "l1nk connects DJ libraries to Pro DJ Link players such as the CDJ-3000 and OMNIS-DUO.",
		Commands: []cli.Command{t.play(), t.serve(), t.sync(), t.watch()},
		Name:     "l1nk",
		Notes:    "SRC is a music folder or a .cdb library (default: the current folder), or another library\nthat \"l1nk serve -h\" lists.",
		Usage:    "[SRC]",
	}
}

func (t tool) log(event string) {
	fmt.Fprintln(t.err, time.Now().Format("15:04:05.000"), "l1nk:", event)
}

func hostname() string {
	host, _ := os.Hostname()
	return host
}

func support(name string) string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "L1NK", name)
}
