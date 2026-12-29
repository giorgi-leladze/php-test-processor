package migration

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fatih/color"
	"github.com/schollz/progressbar/v3"
	"ptp/internal/config"
	"ptp/internal/debug"
	"ptp/internal/domain"
)

// LaravelMigrator implements Migrator for Laravel migrations
type LaravelMigrator struct {
	config          *config.Config
	databaseManager *DatabaseManager
}

// NewLaravelMigrator creates a new LaravelMigrator
func NewLaravelMigrator(cfg *config.Config, dbManager *DatabaseManager) *LaravelMigrator {
	return &LaravelMigrator{
		config:          cfg,
		databaseManager: dbManager,
	}
}

// Run executes migrations for all workers.
// When fresh is true it uses an optimised path: migrate only one database,
// then mysqldump it (tables and rows) and import that into the remaining databases in parallel.
func (lm *LaravelMigrator) Run(workerCount int, fresh bool) error {
	quiet := debug.IsEnabled()

	if !quiet {
		color.Cyan("\n╔════════════════════════════════════════════════════════════╗")
		color.Cyan("║               Running Database Migrations                  ║")
		color.Cyan("╚════════════════════════════════════════════════════════════╝\n")
	}

	debug.Logf("migration: checking/creating databases for %d workers", workerCount)
	availableWorkers, err := lm.databaseManager.CheckAndCreateDatabases(workerCount)
	if err != nil {
		debug.Logf("migration: database check failed: %v", err)
		return fmt.Errorf("failed to check databases: %w", err)
	}

	if len(availableWorkers) == 0 {
		debug.Log("migration: no test databases available")
		return fmt.Errorf("no test databases available")
	}
	debug.Logf("migration: %d workers available", len(availableWorkers))

	if fresh {
		return lm.runFresh(availableWorkers, quiet)
	}
	return lm.runMigrate(availableWorkers, quiet)
}

// runFresh migrates a single database then clones it (tables and rows) into the rest via mysqldump.
func (lm *LaravelMigrator) runFresh(workers []int, quiet bool) error {
	startTime := time.Now()
	primaryWorker := workers[0]
	primaryDB := lm.config.GetDatabaseName(primaryWorker)

	if !quiet {
		color.White("Strategy: migrate:fresh on %s, then clone schema to %d other database(s)\n\n", primaryDB, len(workers)-1)
	}

	// Step 1 – run migrate:fresh on the primary database.
	debug.Logf("migration[fresh]: running migrate:fresh on %s (worker %d)", primaryDB, primaryWorker)
	if !quiet {
		color.Cyan("  [1/3] Running migrate:fresh on %s ...", primaryDB)
	}
	result := lm.runMigrationForWorkerSimple(primaryWorker, true)
	if !result.Success {
		if !quiet {
			color.Red("  ✗ migrate:fresh failed on %s: %v", primaryDB, result.Error)
		}
		return fmt.Errorf("migrate:fresh failed on %s: %w", primaryDB, result.Error)
	}
	if !quiet {
		color.Green("  ✓ migrate:fresh completed on %s", primaryDB)
	}

	if len(workers) == 1 {
		duration := time.Since(startTime)
		if !quiet {
			fmt.Print("\n")
			color.Green("✓ Migrations completed successfully for 1 worker\n")
			color.White("Duration: %s\n", duration.Round(time.Millisecond))
		}
		return nil
	}

	// Step 2 – dump schema from the primary database.
	debug.Logf("migration[fresh]: dumping schema from %s", primaryDB)
	if !quiet {
		color.Cyan("  [2/3] Exporting schema from %s ...", primaryDB)
	}
	schemaSQL, err := lm.dumpSchema(primaryDB)
	if err != nil {
		if !quiet {
			color.Red("  ✗ mysqldump failed: %v", err)
		}
		return fmt.Errorf("mysqldump failed for %s: %w", primaryDB, err)
	}
	debug.Logf("migration[fresh]: schema dump size: %d bytes", len(schemaSQL))
	if !quiet {
		color.Green("  ✓ Schema exported (%d bytes)", len(schemaSQL))
	}

	// Step 3 – import schema into every other worker database in parallel.
	remaining := workers[1:]
	debug.Logf("migration[fresh]: importing schema into %d databases", len(remaining))
	if !quiet {
		color.Cyan("  [3/3] Importing schema into %d database(s) ...", len(remaining))
	}

	var wg sync.WaitGroup
	errCh := make(chan error, len(remaining))
	for _, wid := range remaining {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			dbName := lm.config.GetDatabaseName(id)
			if importErr := lm.importSchema(dbName, schemaSQL); importErr != nil {
				debug.Logf("migration[fresh]: import into %s failed: %v", dbName, importErr)
				errCh <- fmt.Errorf("worker %d (%s): %w", id, dbName, importErr)
			} else {
				debug.Logf("migration[fresh]: import into %s succeeded", dbName)
			}
		}(wid)
	}
	wg.Wait()
	close(errCh)

	var importErrors []string
	for e := range errCh {
		importErrors = append(importErrors, e.Error())
	}

	duration := time.Since(startTime)

	if !quiet {
		fmt.Print("\n")
		if len(importErrors) == 0 {
			color.Green("✓ Migrations completed successfully for all %d workers\n", len(workers))
			color.White("Duration: %s\n", duration.Round(time.Millisecond))
		} else {
			color.Red("✗ Schema import failed for %d database(s):\n", len(importErrors))
			for _, e := range importErrors {
				color.Red("  %s\n", e)
			}
		}
	}
	if len(importErrors) > 0 {
		return fmt.Errorf("schema import failed for %d database(s)", len(importErrors))
	}
	return nil
}

// runMigrate runs non-fresh migrations in parallel across all workers (original behaviour).
func (lm *LaravelMigrator) runMigrate(workers []int, quiet bool) error {
	migrationFiles, err := lm.findMigrationFiles()
	if err != nil {
		debug.Logf("migration: failed to find migration files: %v", err)
		return fmt.Errorf("failed to find migration files: %w", err)
	}
	debug.Logf("migration: found %d migration files", len(migrationFiles))

	migrationCount := len(migrationFiles)
	totalProgress := len(workers) * migrationCount

	if !quiet {
		color.White("Workers: %d | Migration files: %d | Total progress: %d\n\n", len(workers), migrationCount, totalProgress)
	}

	var progressMu sync.Mutex
	completedCount := 0

	var bar *progressbar.ProgressBar
	if quiet {
		bar = progressbar.NewOptions(totalProgress,
			progressbar.OptionSetWriter(io.Discard),
			progressbar.OptionSetVisibility(false),
		)
	} else {
		bar = progressbar.NewOptions(totalProgress,
			progressbar.OptionSetDescription(
				color.CyanString("Migrating: ")+
					color.GreenString("[completed: 0/%d]", totalProgress),
			),
			progressbar.OptionSetWidth(50),
			progressbar.OptionSetTheme(progressbar.Theme{
				Saucer:        color.CyanString("█"),
				SaucerHead:    color.CyanString("█"),
				SaucerPadding: "░",
				BarStart:      "│",
				BarEnd:        "│",
			}),
			progressbar.OptionEnableColorCodes(true),
			progressbar.OptionSetWriter(os.Stderr),
			progressbar.OptionOnCompletion(func() {
				fmt.Fprint(os.Stderr, "\n")
			}),
			progressbar.OptionSetRenderBlankState(true),
		)
	}

	var wg sync.WaitGroup
	results := make(chan domain.MigrationResult, len(workers))
	startTime := time.Now()

	for _, workerID := range workers {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			result := lm.runMigrationForWorker(id, bar, &completedCount, &progressMu, false)
			results <- result
		}(workerID)
	}

	go func() {
		wg.Wait()
		close(results)
	}()

	var failedMigrations []domain.MigrationResult
	for result := range results {
		if !result.Success {
			failedMigrations = append(failedMigrations, result)
		}
	}

	bar.Finish()

	duration := time.Since(startTime)

	if !quiet {
		fmt.Print("\n")
		if len(failedMigrations) == 0 {
			color.Green("✓ Migrations completed successfully for all %d workers\n", len(workers))
			color.White("Duration: %s\n", duration.Round(time.Millisecond))
		} else {
			color.Red("✗ Migration failed for %d worker(s)\n", len(failedMigrations))
			for _, result := range failedMigrations {
				color.Red("  Worker %d (DB: %s): %v\n", result.WorkerID, lm.config.GetDatabaseName(result.WorkerID), result.Error)
			}
		}
	}
	if len(failedMigrations) > 0 {
		return fmt.Errorf("migration failed for %d worker(s)", len(failedMigrations))
	}

	return nil
}

// findMigrationFiles discovers all migration files in database/migrations
func (lm *LaravelMigrator) findMigrationFiles() ([]string, error) {
	migrationsPath := filepath.Join(lm.config.ProjectPath, "database", "migrations")
	var migrationFiles []string

	err := filepath.WalkDir(migrationsPath, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if d.IsDir() {
			return nil
		}

		// Laravel migration files end with .php
		if strings.HasSuffix(d.Name(), ".php") {
			migrationFiles = append(migrationFiles, path)
		}

		return nil
	})

	return migrationFiles, err
}

// runMigrationForWorkerSimple runs a migration for a single worker without progress-bar tracking.
func (lm *LaravelMigrator) runMigrationForWorkerSimple(workerID int, fresh bool) domain.MigrationResult {
	projectAbsPath, err := filepath.Abs(lm.config.ProjectPath)
	if err != nil {
		return domain.MigrationResult{WorkerID: workerID, Success: false, Error: err}
	}

	artisanPath := filepath.Join(projectAbsPath, "artisan")
	migrateCmd := "migrate"
	if fresh {
		migrateCmd = "migrate:fresh"
	}

	cmd := exec.Command("php", artisanPath, migrateCmd, "--env=testing", "--force")
	cmd.Dir = projectAbsPath
	cmd.Env = append(os.Environ(), fmt.Sprintf("DB_DATABASE=%s", lm.config.GetDatabaseName(workerID)))

	output, err := cmd.CombinedOutput()
	if err != nil {
		debug.Logf("migration[w%d]: %s failed: %v\n%s", workerID, migrateCmd, err, string(output))
		return domain.MigrationResult{WorkerID: workerID, Success: false, Output: string(output), Error: err}
	}
	debug.Logf("migration[w%d]: %s completed", workerID, migrateCmd)
	return domain.MigrationResult{WorkerID: workerID, Success: true, Output: string(output)}
}

// dumpSchema runs mysqldump and returns the database's SQL (tables and rows). Only standard
// output is the dump: a warning on standard error must not end up in the SQL.
func (lm *LaravelMigrator) dumpSchema(dbName string) (string, error) {
	args := lm.databaseManager.MySQLDumpArgs(dbName)
	cmd := exec.Command("mysqldump", args...)
	cmd.Env = lm.databaseManager.MySQLEnv()
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%w: %s", err, stderr.String())
	}
	return string(out), nil
}

// importSchema drops all tables in dbName and loads the given SQL schema.
func (lm *LaravelMigrator) importSchema(dbName, schemaSQL string) error {
	args := lm.databaseManager.MySQLArgs(dbName)

	dropCmd := exec.Command("mysql", args...)
	dropCmd.Env = lm.databaseManager.MySQLEnv()
	dropSQL := fmt.Sprintf("SET FOREIGN_KEY_CHECKS=0; "+
		"SELECT CONCAT('DROP TABLE IF EXISTS `',table_name,'`;') FROM information_schema.tables WHERE table_schema='%s'",
		dbName)
	dropCmd.Stdin = strings.NewReader(dropSQL)
	dropOut, err := dropCmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("failed to query tables for drop: %w: %s", err, string(dropOut))
	}

	var dropStatements strings.Builder
	dropStatements.WriteString("SET FOREIGN_KEY_CHECKS=0;\n")
	for _, line := range strings.Split(string(dropOut), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "DROP TABLE") {
			dropStatements.WriteString(line)
			dropStatements.WriteString("\n")
		}
	}
	dropStatements.WriteString("SET FOREIGN_KEY_CHECKS=1;\n")

	if dropStatements.Len() > len("SET FOREIGN_KEY_CHECKS=0;\nSET FOREIGN_KEY_CHECKS=1;\n") {
		execDrop := exec.Command("mysql", args...)
		execDrop.Env = lm.databaseManager.MySQLEnv()
		execDrop.Stdin = strings.NewReader(dropStatements.String())
		if out, err := execDrop.CombinedOutput(); err != nil {
			return fmt.Errorf("failed to drop tables: %w: %s", err, string(out))
		}
	}

	importCmd := exec.Command("mysql", args...)
	importCmd.Env = lm.databaseManager.MySQLEnv()
	importCmd.Stdin = strings.NewReader(schemaSQL)
	if out, err := importCmd.CombinedOutput(); err != nil {
		return fmt.Errorf("failed to import schema: %w: %s", err, string(out))
	}
	return nil
}

// runMigrationForWorker executes migrate or migrate:fresh with streaming output and progress tracking
func (lm *LaravelMigrator) runMigrationForWorker(workerID int, bar *progressbar.ProgressBar, completedCount *int, progressMu *sync.Mutex, fresh bool) domain.MigrationResult {
	projectAbsPath, err := filepath.Abs(lm.config.ProjectPath)
	if err != nil {
		debug.Logf("migration[w%d]: failed to resolve project path: %v", workerID, err)
		return domain.MigrationResult{
			WorkerID: workerID,
			Success:  false,
			Output:   "",
			Error:    fmt.Errorf("failed to get absolute project path: %w", err),
		}
	}

	artisanPath := filepath.Join(projectAbsPath, "artisan")
	ctx := context.Background()

	migrateCmd := "migrate"
	if fresh {
		migrateCmd = "migrate:fresh"
	}

	debug.Logf("migration[w%d]: exec php %s %s --env=testing --force (db=%s)", workerID, artisanPath, migrateCmd, lm.config.GetDatabaseName(workerID))
	cmd := exec.CommandContext(ctx, "php", artisanPath, migrateCmd, "--env=testing", "--force")

	// Set environment variables
	cmd.Env = os.Environ()
	cmd.Env = append(cmd.Env, fmt.Sprintf("DB_DATABASE=%s", lm.config.GetDatabaseName(workerID)))

	// Set working directory
	cmd.Dir = projectAbsPath

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		debug.Logf("migration[w%d]: stdout pipe error: %v", workerID, err)
		return domain.MigrationResult{
			WorkerID: workerID,
			Success:  false,
			Output:   "",
			Error:    fmt.Errorf("failed to create stdout pipe: %w", err),
		}
	}

	stderr, err := cmd.StderrPipe()
	if err != nil {
		debug.Logf("migration[w%d]: stderr pipe error: %v", workerID, err)
		return domain.MigrationResult{
			WorkerID: workerID,
			Success:  false,
			Output:   "",
			Error:    fmt.Errorf("failed to create stderr pipe: %w", err),
		}
	}

	if err := cmd.Start(); err != nil {
		debug.Logf("migration[w%d]: failed to start: %v", workerID, err)
		return domain.MigrationResult{
			WorkerID: workerID,
			Success:  false,
			Output:   "",
			Error:    fmt.Errorf("failed to start command: %w", err),
		}
	}

	var outputBuilder strings.Builder
	var scanWg sync.WaitGroup

	// Helper function to process a line and update progress
	processLine := func(line string) {
		line = strings.TrimSpace(line)
		if line == "" {
			return
		}

		// Skip common Laravel messages that aren't migration progress
		skipPatterns := []string{"Dropping all tables", "Dropped all tables", "Nothing to migrate", "Migration table created"}
		for _, skip := range skipPatterns {
			if strings.Contains(line, skip) {
				return
			}
		}

		// Count this line as a migration progress line
		progressMu.Lock()
		*completedCount++
		currentCount := *completedCount
		maxCount := bar.GetMax()
		progressMu.Unlock()

		// Update progress bar using Set() for absolute value
		bar.Set(currentCount)
		bar.Describe(color.CyanString("Migrating: ") +
			color.GreenString("[completed: %d/%d]", currentCount, maxCount))
	}

	// Stream stdout
	scanWg.Add(1)
	go func() {
		defer scanWg.Done()
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			line := scanner.Text()
			outputBuilder.WriteString(line)
			outputBuilder.WriteString("\n")
			processLine(line)
		}
	}()

	// Stream stderr
	scanWg.Add(1)
	go func() {
		defer scanWg.Done()
		scanner := bufio.NewScanner(stderr)
		for scanner.Scan() {
			line := scanner.Text()
			outputBuilder.WriteString(line)
			outputBuilder.WriteString("\n")
			processLine(line)
		}
	}()

	// Wait for command to complete
	err = cmd.Wait()

	// Wait for all scanners to finish
	scanWg.Wait()

	output := outputBuilder.String()

	if err != nil {
		debug.Logf("migration[w%d]: command failed: %v\noutput:\n%s", workerID, err, output)
	} else {
		debug.Logf("migration[w%d]: completed successfully", workerID)
	}

	return domain.MigrationResult{
		WorkerID: workerID,
		Success:  err == nil,
		Output:   output,
		Error:    err,
	}
}
