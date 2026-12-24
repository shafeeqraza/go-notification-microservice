package domain

import (
	"strconv"
	"strings"
	"testing"
)

func TestFieldBoundaries(t *testing.T) {
	address := "test@example.org"
	valid := Notification{RecipientID: strings.Repeat("a", 128), Type: strings.Repeat("t", 100), Subject: strings.Repeat("世", 200), Body: "\n" + strings.Repeat("a", 7999), Channels: []string{"email"}, Email: &address, Metadata: map[string]string{}}
	for i := range 16 {
		valid.Metadata[strconv.Itoa(i)] = strings.Repeat("x", 512)
	}
	if err := valid.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*Notification){
		"recipient": func(n *Notification) { n.RecipientID += "a" },
		"type":      func(n *Notification) { n.Type += "a" },
		"subject":   func(n *Notification) { n.Subject += "界" },
		"body":      func(n *Notification) { n.Body += "a" },
		"metadata count": func(n *Notification) {
			n.Metadata = map[string]string{}
			for i := range 17 {
				n.Metadata[strconv.Itoa(i)] = ""
			}
		},
		"metadata key":   func(n *Notification) { n.Metadata = map[string]string{strings.Repeat("a", 65): ""} },
		"metadata value": func(n *Notification) { n.Metadata = map[string]string{"key": strings.Repeat("a", 513)} },
	} {
		t.Run(name, func(t *testing.T) {
			n := valid
			change(&n)
			if n.Validate() == nil {
				t.Fatal("over limit")
			}
		})
	}
	for _, s := range []string{"", "bad", "x@y.org,z@y.org", "A <a@example.org>", "a@example.org\r\nBcc:b@example.org", strings.Repeat("a", 251) + "@b.co"} {
		if mailbox(s) {
			t.Fatal("unsafe mailbox")
		}
	}
}
