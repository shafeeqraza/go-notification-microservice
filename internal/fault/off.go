//go:build !resilience

// Package fault exposes inert checkpoints in normal builds.
package fault

func Point(string)     {}
func Sent(string) bool { return false }
