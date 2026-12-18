// Package migrations embeds only this service's versioned migration pairs.
package migrations

import "embed"

//go:embed *.up.sql *.down.sql
var Files embed.FS
