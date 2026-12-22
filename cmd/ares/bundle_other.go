//go:build !linux || !amd64 || android

package main

func installHelper(string) (string, error) { return "", nil }
func helperNotices()                       {}
