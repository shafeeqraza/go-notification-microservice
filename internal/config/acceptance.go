package config

import (
	"errors"
	"os"
	"strconv"
)

type Acceptance struct {
	Database Database
	KeyFile  string
	Budget   int64
}

func LoadAcceptance(development bool) (Acceptance, error) {
	db, err := LoadDatabase()
	if err != nil {
		return Acceptance{}, err
	}
	raw := os.Getenv("NOTIFICATION_STORAGE_BYTES")
	if raw == "" && development {
		raw = "1073741824"
	}
	budget, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || budget <= 0 {
		return Acceptance{}, errors.New("set a positive NOTIFICATION_STORAGE_BYTES")
	}
	path := "/etc/pmf/mailbox.json"
	if development {
		path = ".devkeys/mailbox.json"
	}
	return Acceptance{Database: db, KeyFile: setting("MAILBOX_KEYS_FILE", path), Budget: budget}, nil
}
