//go:build !unix

package l1nk

func reuse(int) error { return nil }
