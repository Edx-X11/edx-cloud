//go:build !windows

package drive

func connectShare(string, string, string) error { return nil }
