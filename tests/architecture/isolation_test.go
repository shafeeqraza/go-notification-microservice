package architecture_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestDatabaseTestBoundaries(t *testing.T) {
	root := "../.."
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == ".git" {
			return filepath.SkipDir
		}
		if !strings.HasSuffix(p, ".go") {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if strings.HasPrefix(rel, "internal/testkit/") {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), p, nil, 0)
		if err != nil {
			return err
		}
		imports := map[string]string{}
		for _, spec := range f.Imports {
			dep, _ := strconv.Unquote(spec.Path.Value)
			canonical := filepath.Base(dep)
			switch dep {
			case "github.com/jackc/pgx/v5":
				canonical = "pgx"
			case "github.com/rabbitmq/amqp091-go":
				canonical = "amqp"
			}
			alias := canonical
			if spec.Name != nil {
				alias = spec.Name.Name
			}
			if alias == "." && strings.HasSuffix(p, "_test.go") {
				t.Errorf("dot import in %s obscures test boundaries", rel)
			}
			imports[alias] = canonical
			if !strings.HasSuffix(p, "_test.go") && strings.HasSuffix(dep, "/testkit") {
				t.Errorf("%s imports test infrastructure", rel)
			}
		}
		if !strings.HasSuffix(p, "_test.go") {
			return nil
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			pkg, ok := sel.X.(*ast.Ident)
			if !ok {
				return true
			}
			switch imports[pkg.Name] + "." + sel.Sel.Name {
			case "pgx.Connect", "pgx.ConnectConfig", "pgxpool.New", "pgxpool.NewWithConfig", "sql.Open", "sql.OpenDB", "postgres.Open", "postgres.NewPool", "migrate.Run", "bootstrap.Run", "amqp.Dial", "amqp.DialConfig":
				switch rel {
				case "tests/integration/postgres/migrations_test.go", "tests/integration/postgres/accept_test.go", "tests/integration/postgres/jobs_test.go", "tests/integration/postgres/transactions_test.go", "internal/postgres/tests/pool_test.go", "cmd/migrate/tests/main_test.go":
				default:
					t.Errorf("%s: route dependency creation through the disposable fixture", rel)
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
