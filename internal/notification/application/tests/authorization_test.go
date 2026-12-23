package application_test

import (
	"notification-service/internal/notification/application"
	"testing"
)

func TestPermissions(t *testing.T) {
	for _, tc := range []struct {
		name, kind, id, scope, required string
		senders                         []string
		allowed                         bool
	}{
		{"approved_sender", "service", "okr", application.Send, application.Send, []string{"okr"}, true},
		{"empty_allowlist", "service", "okr", application.Send, application.Send, nil, false},
		{"unknown_sender", "service", "other", application.Send, application.Send, []string{"okr"}, false},
		{"service_read", "service", "okr", application.Read, application.Read, nil, false},
		{"user_read", "user", "u", application.Read, application.Read, nil, true},
		{"user_update", "user", "u", application.Update, application.Update, nil, true},
		{"user_send", "user", "u", application.Send, application.Send, []string{"u"}, false},
		{"missing_scope", "user", "u", application.Read, application.Update, nil, false},
		{"partial_scope", "user", "u", "notifications:read-all", application.Read, nil, false},
		{"empty_id", "user", "", application.Read, application.Read, nil, false},
		{"invalid_id", "user", "a:b", application.Read, application.Read, nil, false},
		{"unknown_permission", "user", "u", "other", "other", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			principal := application.Principal{Kind: tc.kind, ID: tc.id, Scopes: []string{tc.scope}}
			if got := principal.Allows(tc.required, tc.senders); got != tc.allowed {
				t.Fatalf("allowed=%t; expected %t", got, tc.allowed)
			}
		})
	}
}
