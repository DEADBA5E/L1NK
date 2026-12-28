package nic

import (
	"net"

	"github.com/cockroachdb/errors"
)

func ByName(name string) (*net.Interface, error) {
	ifaces, err := All()
	if err != nil {
		return nil, err
	}
	for _, i := range ifaces {
		if i.Name == name {
			return &i, nil
		}
	}
	return nil, errors.Newf("no such network interface %q", name)
}
