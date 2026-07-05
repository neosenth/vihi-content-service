package integration

import (
	"fmt"
	"os"
	"testing"

	"github.com/jmoiron/sqlx"
	_ "github.com/lib/pq"
)

func TestMain(m *testing.M) {
	db, err := sqlx.Connect("postgres", getTestDatabaseURL())
	if err != nil {
		fmt.Fprintf(os.Stderr, "skipping interaction integration tests: %v\n", err)
		os.Exit(0)
	}
	_ = db.Close()
	os.Exit(m.Run())
}
