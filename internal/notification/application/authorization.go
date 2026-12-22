// Package application owns notification permissions independently of the transport.
package application

import (
	"slices"
	"strings"
)

type Principal struct {
	Kind   string
	ID     string
	Scopes []string
}

const (
	Send   = "notifications:send"
	Read   = "notifications:read"
	Update = "notifications:update"
)

func (p Principal) Allows(permission string, senders []string) bool {
	if p.ID == "" || strings.ContainsAny(p.ID, " :,\t\r\n") || !slices.Contains(p.Scopes, permission) {
		return false
	}
	switch permission {
	case Send:
		return p.Kind == "service" && slices.Contains(senders, p.ID)
	case Read, Update:
		return p.Kind == "user"
	default:
		return false
	}
}
