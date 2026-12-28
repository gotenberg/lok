//go:build !linux

package main

// adoptOrphans does nothing: only Linux hands orphans to another process than
// the first one.
func adoptOrphans() {}
