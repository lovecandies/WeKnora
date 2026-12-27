package types

import (
	"fmt"
	"time"

	"github.com/Tencent/WeKnora/internal/database/dialect"
	"gorm.io/gorm"
)

// KnowledgeTag represents a tag (category) under a specific knowledge base.
// Tags are scoped by knowledge base (and tenant) and are used to categorize
// Knowledge (documents) and FAQ Chunks.
type KnowledgeTag struct {
	// Unique identifier of the tag (UUID)
	ID string `json:"id"                gorm:"type:varchar(36);primaryKey" extensions:"x-agent=tag_id"`
	// SeqID is an auto-increment integer ID for external API usage
	SeqID int64 `json:"seq_id"            gorm:"type:bigint;uniqueIndex;autoIncrement" extensions:"x-agent=tag_seq_id"`
	// Workspace ID
	TenantID uint64 `json:"tenant_id"`
	// Knowledge base ID that this tag belongs to
	KnowledgeBaseID string `json:"knowledge_base_id" gorm:"type:varchar(36);index"`
	// Tag name, unique within the same knowledge base
	Name string `json:"name"              gorm:"type:varchar(128);not null" extensions:"x-agent"`
	// Optional display color
	Color string `json:"color"             gorm:"type:varchar(32)"`
	// Sort order within the same knowledge base
	SortOrder int `json:"sort_order"        gorm:"default:0"`
	// Creation time
	CreatedAt time.Time `json:"created_at"`
	// Last updated time
	UpdatedAt time.Time `json:"updated_at"`
}

// BeforeCreate ensures SeqID is populated for databases that don't support
// autoIncrement on non-primary-key columns (e.g. SQLite).
// On PostgreSQL the DB sequence handles this, so we skip to avoid
// duplicate key races under concurrent inserts.
func (t *KnowledgeTag) BeforeCreate(tx *gorm.DB) error {
	if !dialect.IsSQLite(tx) {
		return nil
	}
	if t.SeqID == 0 {
		nextSeqID, err := nextSQLiteKnowledgeTagSeqID(tx)
		if err != nil || nextSeqID == 0 {
			// Older test databases may not have run migration 000062 yet.
			// Self-heal the counter table and seed it from live rows so seq_id
			// stays monotonic after the first create.
			if ensureErr := ensureSQLiteKnowledgeTagSeqCounter(tx); ensureErr != nil {
				if err != nil {
					return err
				}
				return ensureErr
			}
			nextSeqID, err = nextSQLiteKnowledgeTagSeqID(tx)
			if err != nil {
				return err
			}
		}
		if nextSeqID <= 0 {
			return fmt.Errorf("knowledge tag sequence counter returned invalid seq_id %d", nextSeqID)
		}
		t.SeqID = nextSeqID
	}
	return nil
}

const sqliteKnowledgeTagSeqCounter = "knowledge_tags"

// nextSQLiteKnowledgeTagSeqID atomically increments and returns the SQLite
// high-water mark. The counter table survives hard deletes of knowledge_tags,
// preventing stale seq_id values from being handed to replacement tags.
func nextSQLiteKnowledgeTagSeqID(tx *gorm.DB) (int64, error) {
	var nextSeqID int64
	err := tx.Raw(`
		UPDATE knowledge_tag_sequences
		SET value = value + 1
		WHERE name = ?
		RETURNING value
	`, sqliteKnowledgeTagSeqCounter).Scan(&nextSeqID).Error
	return nextSeqID, err
}

func ensureSQLiteKnowledgeTagSeqCounter(tx *gorm.DB) error {
	if err := tx.Exec(`
		CREATE TABLE IF NOT EXISTS knowledge_tag_sequences (
			name VARCHAR(64) PRIMARY KEY,
			value BIGINT NOT NULL
		)
	`).Error; err != nil {
		return err
	}
	return tx.Exec(`
		INSERT OR IGNORE INTO knowledge_tag_sequences (name, value)
		VALUES (?, COALESCE((SELECT MAX(seq_id) FROM knowledge_tags), 0))
	`, sqliteKnowledgeTagSeqCounter).Error
}

// KnowledgeTagWithStats represents tag information along with usage statistics.
type KnowledgeTagWithStats struct {
	KnowledgeTag
	KnowledgeCount int64 `json:"knowledge_count" extensions:"x-agent"`
	ChunkCount     int64 `json:"chunk_count"`
}

// TagReferenceCounts holds the reference counts for a tag.
type TagReferenceCounts struct {
	KnowledgeCount int64
	ChunkCount     int64
}

// KnowledgeTagRelation represents a many-to-many association between
// a document knowledge entry and a tag in the knowledge_tag_relations table.
type KnowledgeTagRelation struct {
	KnowledgeID string    `gorm:"type:varchar(36);primaryKey"`
	TagID       string    `gorm:"type:varchar(36);primaryKey"`
	CreatedAt   time.Time `gorm:"autoCreateTime"`
}

// TableName overrides the default table name.
func (KnowledgeTagRelation) TableName() string {
	return "knowledge_tag_relations"
}
