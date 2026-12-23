package architecture_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestCoreDependencies keeps infrastructure imports outside business policy.
func TestCoreDependencies(t *testing.T) {
	checkImports(t, "internal/notification", []string{"net/http", "github.com/jackc", "github.com/rabbitmq", "notification-service/internal/transport", "notification-service/internal/postgres", "notification-service/internal/rabbitmq", "notification-service/internal/bootstrap"})
}

func TestHTTPDependencies(t *testing.T) {
	checkImports(t, "internal/transport/http", []string{"github.com/jackc", "github.com/rabbitmq", "notification-service/internal/postgres", "notification-service/internal/rabbitmq", "notification-service/internal/bootstrap"})
}

func checkImports(t *testing.T, directory string, forbidden []string) {
	t.Helper()
	root := filepath.Join("../..", directory)
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, spec := range file.Imports {
			dep, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return err
			}
			for _, blocked := range forbidden {
				if dep == blocked || strings.HasPrefix(dep, blocked+"/") {
					t.Errorf("%s imports %s", path, dep)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
