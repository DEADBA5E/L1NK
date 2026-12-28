//go:build !android

package nic

import "net"

func Addrs(i net.Interface) ([]net.Addr, error) { return i.Addrs() }

func All() ([]net.Interface, error) { return net.Interfaces() }

func Multicast() []net.Interface { return nil }
