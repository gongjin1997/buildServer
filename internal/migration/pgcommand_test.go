package migration

import (
	"context"
	"strings"
	"testing"
)

func TestPGCommandKeepsPasswordsOffTheCommandLine(t *testing.T) {
	cmd, secret, err := pgCommand(context.Background(), "postgres", "pg_dump", "postgres://swr:fixture-pass@db:5432/swr_v4?sslmode=disable&pool_max_conns=9")
	if err != nil {
		t.Fatal(err)
	}
	line := strings.Join(cmd.Args, " ")
	if secret != "fixture-pass" || strings.Contains(line, "fixture-pass") || strings.Contains(line, "pool_max_conns") || !strings.Contains(line, "sslmode=disable") {
		t.Fatalf("unexpected command line: %s", line)
	}
	for _, c := range []struct{ driver, dsn string }{
		{"postgres", "host=db user=swr password=fixture-pass dbname=swr_v4"},
		{"postgres", "mysql://swr@db/swr_v4"},
		{"opengauss", "postgres://swr:fixture-pass@db:5432/swr_v4"},
	} {
		if _, _, err := pgCommand(context.Background(), c.driver, "pg_dump", c.dsn); err == nil {
			t.Fatalf("%s %s must be refused", c.driver, c.dsn)
		}
	}
}
