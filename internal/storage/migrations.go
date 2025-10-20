package storage

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/postgres"
	_ "github.com/golang-migrate/migrate/v4/source/file"
	"github.com/jackc/pgx/v5"
)

type Migrator struct {
	dsn            string
	migrationsPath string
}

func NewMigrator(dsn, migrationsPath string) *Migrator {
	return &Migrator{
		dsn:            dsn,
		migrationsPath: migrationsPath,
	}
}

func (m *Migrator) Up(ctx context.Context) error {
	slog.Info("Running database migrations up", "path", m.migrationsPath)

	migration, err := migrate.New(
		"file://"+m.migrationsPath,
		m.dsn,
	)
	if err != nil {
		return fmt.Errorf("failed to create migration instance: %w", err)
	}
	defer migration.Close()

	if err := migration.Up(); err != nil {
		if errors.Is(err, migrate.ErrNoChange) {
			slog.Info("No new migrations to apply")
			return nil
		}
		return fmt.Errorf("failed to run migrations up: %w", err)
	}

	slog.Info("Database migrations completed successfully")
	return nil
}

func (m *Migrator) Down(ctx context.Context, steps int) error {
	slog.Info("Running database migrations down", "steps", steps)

	migration, err := migrate.New(
		"file://"+m.migrationsPath,
		m.dsn,
	)
	if err != nil {
		return fmt.Errorf("failed to create migration instance: %w", err)
	}
	defer migration.Close()

	if steps > 0 {
		if err := migration.Steps(-steps); err != nil {
			return fmt.Errorf("failed to run migrations down: %w", err)
		}
	} else {
		if err := migration.Down(); err != nil {
			return fmt.Errorf("failed to run migrations down: %w", err)
		}
	}

	slog.Info("Database migrations down completed successfully")
	return nil
}

func (m *Migrator) Version(ctx context.Context) (uint, bool, error) {
	migration, err := migrate.New(
		"file://"+m.migrationsPath,
		m.dsn,
	)
	if err != nil {
		return 0, false, fmt.Errorf("failed to create migration instance: %w", err)
	}
	defer migration.Close()

	version, dirty, err := migration.Version()
	if err != nil {
		if errors.Is(err, migrate.ErrNilVersion) {
			return 0, false, nil
		}
		return 0, false, fmt.Errorf("failed to get migration version: %w", err)
	}

	return version, dirty, nil
}

// CheckConnection verifies database connectivity
func CheckConnection(ctx context.Context, dsn string) error {
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return fmt.Errorf("failed to connect to database: %w", err)
	}
	defer conn.Close(ctx)

	var version string
	err = conn.QueryRow(ctx, "SELECT version()").Scan(&version)
	if err != nil {
		return fmt.Errorf("failed to query database version: %w", err)
	}

	slog.Info("Database connection successful", "version", version[:50]+"...")
	return nil
}

// CreatePartition creates a monthly partition for delivery_attempts table
func CreateMonthlyPartition(ctx context.Context, conn *pgx.Conn, year int, month int) error {
	tableName := fmt.Sprintf("delivery_attempts_%04d_%02d", year, month)
	startDate := fmt.Sprintf("%04d-%02d-01", year, month)

	var endDate string
	if month == 12 {
		endDate = fmt.Sprintf("%04d-01-01", year+1)
	} else {
		endDate = fmt.Sprintf("%04d-%02d-01", year, month+1)
	}

	query := fmt.Sprintf(`
		CREATE TABLE IF NOT EXISTS %s PARTITION OF delivery_attempts 
		FOR VALUES FROM ('%s') TO ('%s')`,
		tableName, startDate, endDate)

	_, err := conn.Exec(ctx, query)
	if err != nil {
		return fmt.Errorf("failed to create partition %s: %w", tableName, err)
	}

	slog.Info("Created delivery_attempts partition", "table", tableName, "start", startDate, "end", endDate)
	return nil
}

// DropOldPartitions removes partitions older than retentionMonths
func DropOldPartitions(ctx context.Context, conn *pgx.Conn, retentionMonths int) error {
	query := `
		SELECT schemaname, tablename 
		FROM pg_tables 
		WHERE tablename LIKE 'delivery_attempts_%' 
		AND schemaname = 'public'
		ORDER BY tablename`

	rows, err := conn.Query(ctx, query)
	if err != nil {
		return fmt.Errorf("failed to query partitions: %w", err)
	}
	defer rows.Close()

	var droppedCount int
	for rows.Next() {
		var schema, table string
		if err := rows.Scan(&schema, &table); err != nil {
			continue
		}

		// Parse table name to extract year/month
		// Format: delivery_attempts_YYYY_MM
		if len(table) < 25 { // delivery_attempts_YYYY_MM = 25 chars
			continue
		}

		var year, month int
		if _, err := fmt.Sscanf(table, "delivery_attempts_%d_%d", &year, &month); err != nil {
			continue
		}

		// Check if partition is older than retention period
		// This is simplified - in production you'd want proper date comparison
		if shouldDropPartition(year, month, retentionMonths) {
			dropQuery := fmt.Sprintf("DROP TABLE IF EXISTS %s", table)
			if _, err := conn.Exec(ctx, dropQuery); err != nil {
				slog.Error("Failed to drop old partition", "table", table, "error", err)
				continue
			}
			slog.Info("Dropped old partition", "table", table)
			droppedCount++
		}
	}

	if droppedCount > 0 {
		slog.Info("Partition cleanup completed", "dropped", droppedCount)
	}
	return nil
}

func shouldDropPartition(year, month, retentionMonths int) bool {
	// Simple implementation - in production you'd use proper date math
	// For now, just drop partitions older than 3 months as an example
	return retentionMonths > 3 && year < 2024 // Placeholder logic
}
