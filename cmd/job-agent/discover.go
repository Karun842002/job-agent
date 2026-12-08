package main

import (
	"context"
	"database/sql"
	"errors"
	"os"

	_ "github.com/jackc/pgx/v5/stdlib"
	"karun.tech/jobagent/internal/company"
)

var newDiscoveryInspector = company.NewInspector

func discoverCompanies(ctx context.Context) error {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		return errors.New("DATABASE_URL is required")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(8)
	return company.DiscoverScheduled(ctx, db, newDiscoveryInspector(db), 100)
}
