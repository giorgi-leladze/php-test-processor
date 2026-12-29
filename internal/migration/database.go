package migration

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"ptp/internal/config"
	"ptp/internal/debug"

	_ "github.com/go-sql-driver/mysql"
	"github.com/joho/godotenv"
)

// DatabaseManager manages test databases
type DatabaseManager struct {
	config *config.Config
}

// NewDatabaseManager creates a new DatabaseManager
func NewDatabaseManager(cfg *config.Config) *DatabaseManager {
	return &DatabaseManager{config: cfg}
}

// CheckAndCreateDatabases checks if test databases exist and creates them if they don't
func (dm *DatabaseManager) CheckAndCreateDatabases(workerCount int) ([]int, error) {
	envPath := filepath.Join(dm.config.ProjectPath, ".env.testing")
	debug.Logf("db: loading env from %s", envPath)
	if err := godotenv.Load(envPath); err != nil {
		debug.Logf("db: .env not loaded: %v (falling back to environment)", err)
	}

	dbHost := os.Getenv("DB_HOST")
	if dbHost == "" {
		dbHost = "127.0.0.1"
	}
	dbPort := os.Getenv("DB_PORT")
	if dbPort == "" {
		dbPort = "3306"
	}
	dbUser := os.Getenv("DB_USERNAME")
	if dbUser == "" {
		dbUser = "root"
	}
	dbPassword := os.Getenv("DB_PASSWORD")
	if dbPassword == "" {
		dbPassword = ""
	}

	dsn := fmt.Sprintf("%s:%s@tcp(%s:%s)/", dbUser, dbPassword, dbHost, dbPort)
	debug.Logf("db: connecting to %s@tcp(%s:%s)/", dbUser, dbHost, dbPort)
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		debug.Logf("db: connection open failed: %v", err)
		return nil, fmt.Errorf("failed to connect to database server: %w", err)
	}
	defer db.Close()

	if err := db.Ping(); err != nil {
		debug.Logf("db: ping failed: %v", err)
		return nil, fmt.Errorf("failed to ping database server: %w", err)
	}
	debug.Log("db: connection established")

	availableWorkers := make([]int, 0, workerCount)
	var createdCount int

	for i := 1; i <= workerCount; i++ {
		dbName := dm.config.GetDatabaseName(i)

		exists, err := dm.databaseExists(db, dbName)
		if err != nil {
			debug.Logf("db: failed to check database %s: %v", dbName, err)
			return nil, fmt.Errorf("failed to check database %s: %w", dbName, err)
		}

		if !exists {
			debug.Logf("db: creating database %s", dbName)
			if err := dm.createDatabase(db, dbName); err != nil {
				debug.Logf("db: failed to create database %s: %v", dbName, err)
				return nil, fmt.Errorf("failed to create database %s: %w", dbName, err)
			}
			createdCount++
		}

		availableWorkers = append(availableWorkers, i)
	}

	return availableWorkers, nil
}

// databaseExists checks if a database exists
func (dm *DatabaseManager) databaseExists(db *sql.DB, dbName string) (bool, error) {
	var exists bool
	query := "SELECT EXISTS(SELECT SCHEMA_NAME FROM INFORMATION_SCHEMA.SCHEMATA WHERE SCHEMA_NAME = ?)"
	err := db.QueryRow(query, dbName).Scan(&exists)
	return exists, err
}

// createDatabase creates a new database
func (dm *DatabaseManager) createDatabase(db *sql.DB, dbName string) error {
	// Sanitize database name to prevent SQL injection
	if !dm.isValidDatabaseName(dbName) {
		return fmt.Errorf("invalid database name: %s", dbName)
	}

	query := fmt.Sprintf("CREATE DATABASE IF NOT EXISTS `%s`", dbName)
	_, err := db.Exec(query)
	return err
}

// MySQLDumpArgs returns command-line arguments for mysqldump. The dump keeps the rows as well
// as the tables: a freshly migrated database holds the migrations table and whatever the
// migrations insert (roles, lookup values), and a copy without them would differ from the
// database it was taken from.
func (dm *DatabaseManager) MySQLDumpArgs(dbName string) []string {
	return dm.mysqlCLIArgs(dbName, true)
}

// MySQLArgs returns command-line arguments for the mysql client.
func (dm *DatabaseManager) MySQLArgs(dbName string) []string {
	return dm.mysqlCLIArgs(dbName, false)
}

// MySQLEnv returns the environment for the mysql and mysqldump clients. The password goes in
// MYSQL_PWD, not on the command line, where it shows in the process list and makes the
// clients print a warning (which mysqldump would mix into the dump).
func (dm *DatabaseManager) MySQLEnv() []string {
	env := os.Environ()
	if password := os.Getenv("DB_PASSWORD"); password != "" {
		env = append(env, "MYSQL_PWD="+password)
	}
	return env
}

func (dm *DatabaseManager) mysqlCLIArgs(dbName string, dump bool) []string {
	host := os.Getenv("DB_HOST")
	if host == "" {
		host = "127.0.0.1"
	}
	port := os.Getenv("DB_PORT")
	if port == "" {
		port = "3306"
	}
	user := os.Getenv("DB_USERNAME")
	if user == "" {
		user = "root"
	}
	args := []string{"-h", host, "-P", port, "-u", user}
	if dump {
		// No tablespaces: MySQL 8 otherwise needs the PROCESS privilege for a dump.
		// No GTID_PURGED: with GTIDs on, the copy would try to reset the server's GTID set
		// and fail ("@@GLOBAL.GTID_PURGED cannot be changed").
		args = append(args, "--no-tablespaces", "--skip-comments", "--set-gtid-purged=OFF")
	}
	args = append(args, dbName)
	return args
}

// isValidDatabaseName validates database name (basic check)
func (dm *DatabaseManager) isValidDatabaseName(name string) bool {
	// Only allow alphanumeric, underscore, and specific patterns
	if len(name) == 0 || len(name) > 64 {
		return false
	}
	// Check for SQL injection patterns
	invalidChars := []string{"'", "\"", ";", "--", "/*", "*/", "DROP", "DELETE", "TRUNCATE"}
	upperName := strings.ToUpper(name)
	for _, char := range invalidChars {
		if strings.Contains(upperName, char) {
			return false
		}
	}
	return true
}
