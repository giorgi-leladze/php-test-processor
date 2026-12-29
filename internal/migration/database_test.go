package migration

import (
	"strings"
	"testing"

	"ptp/internal/config"
)

func TestMySQLClientsGetThePasswordFromTheEnvironment(t *testing.T) {
	t.Setenv("DB_HOST", "db")
	t.Setenv("DB_PORT", "3307")
	t.Setenv("DB_USERNAME", "ci")
	t.Setenv("DB_PASSWORD", "s3cret")
	dm := NewDatabaseManager(config.New())

	for _, args := range [][]string{dm.MySQLArgs("testing_2"), dm.MySQLDumpArgs("testing_1")} {
		joined := strings.Join(args, " ")
		if strings.Contains(joined, "s3cret") {
			t.Errorf("password on the command line: %q", joined)
		}
		if !strings.HasPrefix(joined, "-h db -P 3307 -u ci") || args[len(args)-1][:8] != "testing_" {
			t.Errorf("unexpected args: %q", joined)
		}
	}

	found := false
	for _, kv := range dm.MySQLEnv() {
		if kv == "MYSQL_PWD=s3cret" {
			found = true
		}
	}
	if !found {
		t.Error("MYSQL_PWD not set")
	}
}

func TestDumpKeepsRows(t *testing.T) {
	dm := NewDatabaseManager(config.New())
	joined := strings.Join(dm.MySQLDumpArgs("testing_1"), " ")
	if strings.Contains(joined, "--no-data") {
		t.Errorf("the dump drops the rows (migrations table, seeded data): %q", joined)
	}
	for _, flag := range []string{"--no-tablespaces", "--set-gtid-purged=OFF"} {
		if !strings.Contains(joined, flag) {
			t.Errorf("missing %s: %q", flag, joined)
		}
	}
}
