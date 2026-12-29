package schema

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/wongyiuming/FrontierCloud-Gin-Plain/migrations"
)

var definition = regexp.MustCompile("(?i)^CREATE (?:UNIQUE )?(TABLE|INDEX)(?: IF NOT EXISTS)?\\s+[" + "\x60" + "\"]?(\\w+)")

// Initialize creates the selected version in an empty database or verifies an existing database.
func Initialize(ctx context.Context, db *sql.DB, backend string) error {
	statements, err := migrations.Statements(backend)
	if err != nil {
		return err
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err = conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return err
	}
	defer conn.ExecContext(context.WithoutCancel(ctx), "ROLLBACK")
	var objects int
	if err = conn.QueryRowContext(ctx, "SELECT COUNT(*) FROM sqlite_schema WHERE name NOT GLOB 'sqlite_*'").Scan(&objects); err != nil {
		return err
	}
	if objects == 0 {
		for _, statement := range statements {
			if _, err = conn.ExecContext(ctx, statement); err != nil {
				return fmt.Errorf("initialize schema: %w", err)
			}
		}
		if _, err = conn.ExecContext(ctx, "INSERT INTO ip_security_projection(singleton) VALUES (1)"); err != nil {
			return err
		}
		if _, err = conn.ExecContext(ctx, "INSERT INTO frontiercloud_schema VALUES (1, ?, ?)", migrations.Generation, time.Now().Unix()); err != nil {
			return err
		}
	}
	if err = verifySQLite(ctx, conn, statements, migrations.Generation); err != nil {
		return err
	}
	_, err = conn.ExecContext(ctx, "COMMIT")
	return err
}

func requireGeneration(ctx context.Context, conn *sql.Conn, expected int) error {
	var generation int
	if err := conn.QueryRowContext(ctx, "SELECT generation FROM frontiercloud_schema WHERE singleton=1 AND (SELECT COUNT(*) FROM frontiercloud_schema)=1").Scan(&generation); err != nil {
		return fmt.Errorf("cannot read installed schema version (requires %d): %w", expected, err)
	}
	if generation != expected {
		return fmt.Errorf("installed schema version %d differs from required version %d", generation, expected)
	}
	return nil
}

func verifySQLite(ctx context.Context, conn *sql.Conn, statements []string, generation int) error {
	var issues []error
	if err := requireGeneration(ctx, conn, generation); err != nil {
		issues = append(issues, err)
	}
	rows, err := conn.QueryContext(ctx, "SELECT name,sql FROM sqlite_schema WHERE sql IS NOT NULL AND name NOT GLOB 'sqlite_*'")
	if err != nil {
		return err
	}
	defer rows.Close()
	objects := map[string]string{}
	for rows.Next() {
		var name, ddl string
		if err := rows.Scan(&name, &ddl); err != nil {
			return err
		}
		if _, exists := objects[name]; exists {
			issues = append(issues, fmt.Errorf("duplicate schema object %s", name))
		}
		objects[name] = ddl
	}
	if err := rows.Err(); err != nil {
		return err
	}
	var reference *sql.DB
	for _, ddl := range statements {
		match := definition.FindStringSubmatch(ddl)
		if len(match) != 3 {
			return fmt.Errorf("invalid embedded schema definition")
		}
		kind, name := strings.ToLower(match[1]), match[2]
		actual, present := objects[name]
		delete(objects, name)
		switch {
		case !present:
			issues = append(issues, fmt.Errorf("missing %s %s", kind, name))
		case actual == strings.Replace(ddl, " IF NOT EXISTS", "", 1):
			continue
		case kind == "index":
			issues = append(issues, fmt.Errorf("incompatible index %s", name))
		default:
			if reference == nil {
				reference, err = sql.Open("sqlite", ":memory:")
				if err != nil {
					return err
				}
				defer reference.Close()
				reference.SetMaxOpenConns(1)
				for _, statement := range statements {
					if _, err = reference.ExecContext(ctx, statement); err != nil {
						return fmt.Errorf("load reference schema: %w", err)
					}
				}
			}
			issues = append(issues, compareColumns(ctx, conn, reference, name))
		}
	}
	// A populated store must match this release exactly. Inspect schema names only.
	for name := range objects {
		issues = append(issues, fmt.Errorf("unexpected schema object %s", name))
	}
	if len(issues) != 0 {
		return fmt.Errorf("database schema does not match this release:\n%w", errors.Join(issues...))
	}
	return nil
}

type column struct {
	name, dataType              string
	notNull, primaryKey, hidden int
	defaultValue                sql.NullString
}

func columns(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, table string) ([]column, error) {
	rows, err := q.QueryContext(ctx, `SELECT name,type,"notnull",dflt_value,pk,hidden FROM pragma_table_xinfo(?) ORDER BY cid`, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []column
	for rows.Next() {
		var c column
		if err := rows.Scan(&c.name, &c.dataType, &c.notNull, &c.defaultValue, &c.primaryKey, &c.hidden); err != nil {
			return nil, err
		}
		result = append(result, c)
	}
	return result, rows.Err()
}

func compareColumns(ctx context.Context, actual *sql.Conn, reference *sql.DB, table string) error {
	current, err := columns(ctx, actual, table)
	if err != nil {
		return fmt.Errorf("table %s: inspect columns: %w", table, err)
	}
	expected, err := columns(ctx, reference, table)
	if err != nil {
		return fmt.Errorf("table %s: inspect reference columns: %w", table, err)
	}
	var differences []string
	for _, target := range expected {
		index := slices.IndexFunc(current, func(c column) bool { return c.name == target.name })
		if index < 0 {
			differences = append(differences, "missing column "+target.name)
		} else if current[index] != target {
			differences = append(differences, "incompatible column "+target.name)
		}
	}
	for _, found := range current {
		if !slices.ContainsFunc(expected, func(c column) bool { return c.name == found.name }) {
			differences = append(differences, "unexpected column "+found.name)
		}
	}
	if len(differences) == 0 {
		differences = append(differences, "definition differs; compare constraints, column order, and CREATE TABLE")
	}
	return fmt.Errorf("table %s: %s", table, strings.Join(differences, ", "))
}

// VerifyPreparedSQLiteRuntime checks the fixed schema without initializing a database.
func VerifyPreparedSQLiteRuntime(ctx context.Context, db *sql.DB) error {
	return VerifySQLiteSnapshot(ctx, db, migrations.Generation)
}

// VerifySQLiteSnapshot checks an offline copy against a particular generation.
// Runtime and maintenance entry points always require the current generation.
func VerifySQLiteSnapshot(ctx context.Context, db *sql.DB, generation int) error {
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	statements, err := migrations.SQLiteSnapshot(generation)
	if err != nil {
		return err
	}
	return verifySQLite(ctx, conn, statements, generation)
}
