package httpapi

import (
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"maps"
	"regexp"
	"strings"

	"notification-service/internal/notification/domain"
)

type createBody struct {
	RecipientID string         `json:"recipient_id"`
	Type        string         `json:"type"`
	Subject     string         `json:"subject"`
	Body        string         `json:"body"`
	Channels    []string       `json:"channels"`
	Email       jsontext.Value `json:"email"`
	Metadata    jsontext.Value `json:"metadata"`
}

var expectedObject = errors.New("expected a JSON object")
var publicFieldName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]{0,63}$`)

func jsonMessage(err error) string {
	var semantic *jsonv2.SemanticError
	switch {
	case errors.Is(err, expectedObject):
		return "The request body must be a JSON object."
	case errors.Is(err, jsontext.ErrDuplicateName):
		return "The request body contains a duplicate JSON field."
	case errors.As(err, &semantic):
		if errors.Is(err, jsonv2.ErrUnknownName) {
			name := semantic.JSONPointer.LastToken()
			if publicFieldName.MatchString(name) {
				return "Unknown field '" + name + "'."
			}
			return "The request body contains an unknown field."
		}
		switch semantic.JSONPointer {
		case "/recipient_id", "/type", "/subject", "/body":
			return "Field '" + semantic.JSONPointer.LastToken() + "' must be a string."
		case "/channels":
			return "The channels field must be an array of strings."
		}
		if strings.HasPrefix(string(semantic.JSONPointer), "/channels/") {
			return "Each channel must be a string."
		}
	}
	return "The request body contains invalid JSON."
}

// JSON v2 rejects invalid Unicode, duplicate names and case mismatches.
func decodeNotification(data []byte) (domain.Notification, error) {
	var input createBody
	var n domain.Notification
	if jsontext.Value(data).Kind() != '{' && jsontext.Value(data).IsValid() {
		return n, expectedObject
	}
	if err := jsonv2.Unmarshal(data, &input, jsonv2.RejectUnknownMembers(true)); err != nil {
		return n, err
	}
	n = domain.Notification{RecipientID: input.RecipientID, Type: input.Type, Subject: input.Subject, Body: input.Body, Channels: input.Channels}
	fields := domain.Fields{}
	if input.Email != nil {
		var address string
		if input.Email.Kind() != '"' || jsonv2.Unmarshal(input.Email, &address) != nil {
			fields["email"] = "Email must be a string containing one address."
		} else {
			n.Email = &address
		}
	}
	if input.Metadata != nil {
		var pairs map[string]*string
		if input.Metadata.Kind() != '{' || jsonv2.Unmarshal(input.Metadata, &pairs) != nil {
			fields["metadata"] = "Metadata must be an object with string values."
		} else {
			n.Metadata = make(map[string]string, len(pairs))
			for k, v := range pairs {
				if v == nil {
					fields["metadata"] = "Metadata values must be strings."
					break
				}
				n.Metadata[k] = *v
			}
		}
	}
	if len(fields) > 0 {
		all := n.ValidationErrors()
		maps.Copy(all, fields)
		return n, all
	}
	return n, nil
}
