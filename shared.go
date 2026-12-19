package l1nk

import (
	"net"
	"syscall"

	"github.com/cockroachdb/errors"
)

var shared = net.ListenConfig{Control: func(_, _ string, c syscall.RawConn) error {
	var serr error
	err := c.Control(func(fd uintptr) { serr = reuse(int(fd)) })
	return errors.CombineErrors(err, serr)
}}
