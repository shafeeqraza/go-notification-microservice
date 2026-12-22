package application_test

import (
	"notification-service/internal/notification/application"
	"testing"
)

func TestPermissions(t *testing.T) {
	allowed := []string{"okr-service"}
	p := application.Principal{Kind: "service", ID: "okr-service", Scopes: []string{application.Send, application.Read}}
	if p.Allows(application.Read, allowed) || p.Allows(application.Send, nil) || !p.Allows(application.Send, allowed) {
		t.Fatal("service policy")
	}
	p.Kind = "user"
	if p.Allows(application.Send, allowed) || !p.Allows(application.Read, nil) || p.Allows(application.Update, nil) {
		t.Fatal("user policy")
	}
	p.Scopes = []string{"notifications:read-all"}
	if p.Allows(application.Read, nil) {
		t.Fatal("partial scope granted")
	}
	p.ID = ""
	p.Scopes = []string{application.Read}
	if p.Allows(application.Read, nil) {
		t.Fatal("empty ID granted")
	}
}
