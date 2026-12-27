package database

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSQLiteKnowledgeTagSequenceMigrationSeedsHighWaterMark(t *testing.T) {
	repoRoot := sqliteRepoRoot(t)
	legacyRoot := copySQLiteMigrationsThrough(t, repoRoot, 61)
	dbPath := filepath.Join(t.TempDir(), "knowledge-tags.db")
	legacyOpts := MigrationOptions{
		SQLiteDBPath:  dbPath,
		MigrationsDir: filepath.Join(legacyRoot, "migrations", "sqlite"),
	}
	require.NoError(t, RunMigrationsWithOptions("sqlite3://unused", legacyOpts))

	db := openSQLiteDB(t, dbPath)
	_, err := db.Exec(`
		INSERT INTO knowledge_tags (id, seq_id, tenant_id, knowledge_base_id, name)
		VALUES ('tag-a', 3, 1, 'kb', 'alpha'), ('tag-b', 7, 1, 'kb', 'beta')
	`)
	require.NoError(t, err)

	require.NoError(t, RunMigrationsWithOptions("sqlite3://unused", MigrationOptions{SQLiteDBPath: dbPath}))

	var value int64
	require.NoError(t, db.QueryRow(
		"SELECT value FROM knowledge_tag_sequences WHERE name = 'knowledge_tags'",
	).Scan(&value))
	require.Equal(t, int64(7), value, "migration must seed from the existing maximum seq_id")
}
