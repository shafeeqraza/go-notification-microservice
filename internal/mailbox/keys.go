// Package mailbox protects stored email destinations.
package mailbox

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/json/v2"
	"errors"
	"os"
	"regexp"
)

var invalid = errors.New("invalid mailbox key file")
var unreadable = errors.New("cannot read protected mailbox")
var keyID = regexp.MustCompile("^[a-zA-Z0-9._-]{1,64}$")

type Keys struct {
	active string
	keys   map[string]cipher.AEAD
}

func Load(path string) (*Keys, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, invalid
	}
	var cfg struct {
		Active string            `json:"active"`
		Keys   map[string][]byte `json:"keys"`
	}
	if json.Unmarshal(data, &cfg, json.RejectUnknownMembers(true)) != nil || cfg.Keys[cfg.Active] == nil {
		return nil, invalid
	}
	ring := &Keys{cfg.Active, make(map[string]cipher.AEAD)}
	for id, raw := range cfg.Keys {
		if !keyID.MatchString(id) || len(raw) != 32 {
			return nil, invalid
		}
		block, err := aes.NewCipher(raw)
		if err != nil {
			return nil, invalid
		}
		aead, err := cipher.NewGCMWithRandomNonce(block)
		if err != nil {
			return nil, invalid
		}
		ring.keys[id] = aead
	}
	return ring, nil
}

// Envelope: version byte, ID length byte, ID, random nonce, ciphertext and tag.
// Authenticate both the envelope header and the parent notification UUID.
func (k *Keys) Seal(notificationID, address string) []byte {
	header := append([]byte{1, byte(len(k.active))}, k.active...)
	return k.keys[k.active].Seal(header, nil, []byte(address), []byte(string(header)+notificationID))
}

func (k *Keys) Open(notificationID string, data []byte) (string, error) {
	if len(data) < 2 || data[0] != 1 {
		return "", unreadable
	}
	start := 2 + int(data[1])
	if start > len(data) {
		return "", unreadable
	}
	aead := k.keys[string(data[2:start])]
	if aead == nil || len(data)-start < aead.Overhead() {
		return "", unreadable
	}
	address, err := aead.Open(nil, nil, data[start:], []byte(string(data[:start])+notificationID))
	if err != nil {
		return "", unreadable
	}
	return string(address), nil
}
