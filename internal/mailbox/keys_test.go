package mailbox_test

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"notification-service/internal/devtools/devkeys"
	"notification-service/internal/mailbox"
)

func TestMailboxRotation(t *testing.T) {
	dir := t.TempDir()
	if err := devkeys.Mailbox(dir); err != nil {
		t.Fatal(err)
	}
	if devkeys.Mailbox(dir) == nil {
		t.Fatal("overwrote mailbox key")
	}
	path := filepath.Join(dir, "mailbox.json")
	first, err := mailbox.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	const address = "private@example.org"
	data := first.Seal("id", address)
	if bytes.Contains(data, []byte(address)) || bytes.Equal(data, first.Seal("id", address)) {
		t.Fatal("unsafe ciphertext")
	}
	raw, _ := os.ReadFile(path)
	next := strings.Replace(string(raw), `"active":"dev-1"`, `"active":"dev-2"`, 1)
	next = strings.Replace(next, `"keys":{`, `"keys":{"dev-2":"`+base64.StdEncoding.EncodeToString(make([]byte, 32))+`",`, 1)
	if err := os.WriteFile(path, []byte(next), 0600); err != nil {
		t.Fatal(err)
	}
	rotated, err := mailbox.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := rotated.Open("id", data); err != nil || got != address {
		t.Fatal("cannot recover old address")
	}
	if _, err := first.Open("id", rotated.Seal("id", address)); err == nil {
		t.Fatal("wrong key accepted")
	}
	if _, err := rotated.Open("other", data); err == nil {
		t.Fatal("wrong notification accepted")
	}
	data[len(data)-1] ^= 1
	for _, bad := range [][]byte{data, nil, {1, 255}} {
		if _, err := rotated.Open("id", bad); err == nil {
			t.Fatal("invalid envelope accepted")
		}
	}
	for _, bad := range []string{"{}", `{"active":"x","keys":{"x":"AA=="}}`, `{"active":"x","keys":{}}`} {
		if err := os.WriteFile(path, []byte(bad), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := mailbox.Load(path); err == nil {
			t.Fatal("invalid key file")
		}
	}
}
