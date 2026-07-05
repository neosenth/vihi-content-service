package migrations

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInitSchemaCreatesTimescaleContentEventsWithoutPartitionFallback(t *testing.T) {
	path := filepath.Join("001_init_schema.up.sql")
	payload, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("os.ReadFile(%s): %v", path, err)
	}

	sql := string(payload)
	requiredSnippets := []string{
		`RAISE EXCEPTION 'timescaledb extension is required before running interaction init schema'`,
		`SELECT create_hypertable(`,
	}
	for _, snippet := range requiredSnippets {
		if !strings.Contains(sql, snippet) {
			t.Fatalf("expected migration to contain %q", snippet)
		}
	}

	forbiddenSnippets := []string{
		`content_events_default`,
		`PARTITION OF content_events DEFAULT`,
		`) PARTITION BY RANGE (server_timestamp)`,
	}
	for _, snippet := range forbiddenSnippets {
		if strings.Contains(sql, snippet) {
			t.Fatalf("expected migration to avoid fallback snippet %q", snippet)
		}
	}
}
