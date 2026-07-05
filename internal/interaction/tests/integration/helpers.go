package integration

import "os"

// getTestDatabaseURL returns the database URL for integration tests
func getTestDatabaseURL() string {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		// Use same database as dev for now (in production, use separate test DB)
		url = "postgres://vihi:vihi123@localhost:5432/vihi_db?sslmode=disable"
	}
	return url
}
