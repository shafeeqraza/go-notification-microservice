// Package domain defines the rules for a single recipient notification.
package domain

import (
	"fmt"
	"net/mail"
	"strings"
	"unicode/utf8"
)

type Notification struct {
	RecipientID, Type, Subject, Body string
	Channels                         []string
	Email                            *string
	Metadata                         map[string]string
}

// Fields contains only public field names and safe descriptions.
type Fields map[string]string

func (Fields) Error() string { return "invalid notification" }

func bounded(value string, limit int) bool {
	return utf8.ValidString(value) && !strings.ContainsRune(value, 0) && utf8.RuneCountInString(value) <= limit
}

func (n Notification) Validate() error {
	if fields := n.ValidationErrors(); len(fields) > 0 {
		return fields
	}
	return nil
}

func (n Notification) ValidationErrors() Fields {
	fields := Fields{}
	for _, f := range []struct {
		name, label, value string
		max                int
	}{
		{"recipient_id", "Recipient ID", n.RecipientID, 128},
		{"type", "Type", n.Type, 100},
		{"subject", "Subject", n.Subject, 200},
		{"body", "Body", n.Body, 8000},
	} {
		switch {
		case strings.TrimSpace(f.value) == "":
			fields[f.name] = f.label + " is required."
		case !utf8.ValidString(f.value) || strings.ContainsRune(f.value, 0):
			fields[f.name] = f.label + " must be valid UTF-8 without null characters."
		case utf8.RuneCountInString(f.value) > f.max:
			fields[f.name] = fmt.Sprintf("%s must be at most %d characters.", f.label, f.max)
		}
	}
	if fields["subject"] == "" && strings.ContainsAny(n.Subject, "\r\n") {
		fields["subject"] = "Subject must be a single line."
	}
	seen := map[string]bool{}
	if n.Channels == nil {
		fields["channels"] = "The channels field is required. Use [] for inbox only."
	}
	for _, c := range n.Channels {
		if (c != "email" && c != "push") || seen[c] {
			fields["channels"] = "Use push or email at most once each."
		}
		seen[c] = true
	}
	if seen["email"] {
		if n.Email == nil || strings.TrimSpace(*n.Email) == "" {
			fields["email"] = "Email is required when the email channel is selected."
		} else if !mailbox(*n.Email) {
			fields["email"] = "Supply one valid email address of at most 254 bytes."
		}
	} else if n.Email != nil {
		fields["email"] = "Omit email unless the email channel is requested."
	}
	if len(n.Metadata) > 16 {
		fields["metadata"] = "Use at most 16 entries."
	}
	for k, v := range n.Metadata {
		if strings.TrimSpace(k) == "" || !bounded(k, 64) || !bounded(v, 512) {
			fields["metadata"] = "Supply nonblank keys up to 64 characters and values up to 512 characters."
		}
	}
	return fields
}

func mailbox(s string) bool {
	if len(s) > 254 || strings.ContainsAny(s, "\r\n\x00") {
		return false
	}
	a, err := mail.ParseAddress(s)
	return err == nil && a.Name == "" && a.Address == s
}
