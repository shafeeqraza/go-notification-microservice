package application

import (
	"context"
	"errors"
	"testing"

	"notification-service/internal/notification/domain"
)

type singleReceipt struct{ stored Receipt }

func (s *singleReceipt) ReserveOrLoad(_ context.Context, _ Request, c Receipt) (Receipt, error) {
	if s.stored.ID == "" {
		c.ID = "original"
		s.stored = c
	}
	return s.stored, nil
}
func TestFingerprintReplay(t *testing.T) {
	address := "a@example.org"
	n := domain.Notification{RecipientID: "001", Subject: "Title", Type: "test", Body: "Message", Channels: []string{"email", "push"}, Email: &address}
	store := &singleReceipt{}
	svc := Acceptor{Store: store}
	accept := func(n domain.Notification) error {
		id, err := svc.Accept(t.Context(), Request{Source: "okr", Key: "same", Notification: n})
		if err == nil && id != "original" {
			t.Fatal("wrong id")
		}
		return err
	}
	if err := accept(n); err != nil {
		t.Fatal(err)
	}
	n.Channels = []string{"push", "email"}
	n.Metadata = map[string]string{}
	if err := accept(n); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*domain.Notification){
		"recipient": func(n *domain.Notification) { n.RecipientID = "1" },
		"subject":   func(n *domain.Notification) { n.Subject += " " },
		"type":      func(n *domain.Notification) { n.Type = "other" },
		"body":      func(n *domain.Notification) { n.Body += "!" },
		"email":     func(n *domain.Notification) { a := "b@example.org"; n.Email = &a },
		"channels":  func(n *domain.Notification) { n.Channels = []string{"email"} },
		"metadata":  func(n *domain.Notification) { n.Metadata = map[string]string{"x": "y"} },
	} {
		t.Run(name, func(t *testing.T) {
			copy := n
			change(&copy)
			if !errors.Is(accept(copy), ErrConflict) {
				t.Fatal("missing conflict")
			}
		})
	}
	store.stored.Version = 2
	if !errors.Is(accept(n), ErrUnavailable) {
		t.Fatal("unsupported version accepted")
	}
}
