package im

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/golang-migrate/migrate/v4"
	sqlitemigrate "github.com/golang-migrate/migrate/v4/database/sqlite3"
	_ "github.com/golang-migrate/migrate/v4/source/file"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type resolutionSessionService struct {
	interfaces.SessionService
	db          *gorm.DB
	afterCreate func()
}

func (s *resolutionSessionService) CreateSession(ctx context.Context, session *types.Session) (*types.Session, error) {
	if err := s.db.WithContext(ctx).Create(session).Error; err != nil {
		return nil, err
	}
	if hook := s.afterCreate; hook != nil {
		s.afterCreate = nil
		hook()
	}
	return session, nil
}

// Use the shipped migrations: AutoMigrate does not install the partial unique
// indexes that determine whether these resolutions succeed in production.
func newResolutionService(t *testing.T) *Service {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "sessions.db")), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	driver, err := sqlitemigrate.WithInstance(sqlDB, &sqlitemigrate.Config{})
	require.NoError(t, err)
	root, err := filepath.Abs(filepath.Join("..", "..", "migrations", "sqlite"))
	require.NoError(t, err)
	m, err := migrate.NewWithDatabaseInstance("file://"+root, "sqlite3", driver)
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = m.Close() })
	require.NoError(t, m.Up())
	return &Service{db: db, sessionService: &resolutionSessionService{db: db}}
}

func resolveTestMessageInChat(
	t *testing.T,
	s *Service,
	platform Platform,
	user, chat, thread, agent, mode string,
) *ChannelSession {
	t.Helper()
	cs, err := s.resolveSession(context.Background(), &IncomingMessage{
		Platform: platform, UserID: user, ChatID: chat, ThreadID: thread, Content: "hello",
	}, 1, agent, "channel", mode)
	require.NoError(t, err)
	return cs
}

func resolveTestMessage(t *testing.T, s *Service, user, thread, agent, mode string) *ChannelSession {
	t.Helper()
	return resolveTestMessageInChat(t, s, PlatformFeishu, user, "group", thread, agent, mode)
}

func TestSessionResolutionSeparatesThreadsForTheSameUser(t *testing.T) {
	s := newResolutionService(t)
	first := resolveTestMessage(t, s, "alice", "topic-1", "agent", "thread")
	second := resolveTestMessage(t, s, "alice", "topic-2", "agent", "thread")
	require.NotEqual(t, first.SessionID, second.SessionID)
	require.Equal(t, first.SessionID, resolveTestMessage(t, s, "alice", "topic-1", "agent", "thread").SessionID)
	require.Equal(t, first.SessionID, resolveTestMessage(t, s, "bob", "topic-1", "agent", "thread").SessionID)
}

func TestSessionResolutionSharesChatForDifferentUsers(t *testing.T) {
	s := newResolutionService(t)
	first := resolveTestMessageInChat(t, s, PlatformFeishu, "alice", "group-1", "", "agent", "chat")
	second := resolveTestMessageInChat(t, s, PlatformFeishu, "bob", "group-1", "", "agent", "chat")
	require.Equal(t, first.SessionID, second.SessionID)
	require.Empty(t, first.UserID)

	otherChat := resolveTestMessageInChat(t, s, PlatformFeishu, "alice", "group-2", "", "agent", "chat")
	require.NotEqual(t, first.SessionID, otherChat.SessionID)

	// Without a chat ID, chat mode must not merge unrelated direct messages.
	dmAlice := resolveTestMessageInChat(t, s, PlatformFeishu, "alice", "", "", "agent", "chat")
	dmBob := resolveTestMessageInChat(t, s, PlatformFeishu, "bob", "", "", "agent", "chat")
	require.NotEqual(t, dmAlice.SessionID, dmBob.SessionID)
	require.Equal(t, dmAlice.SessionID,
		resolveTestMessageInChat(t, s, PlatformFeishu, "alice", "", "", "agent", "chat").SessionID)
}

func TestSessionResolutionKeepsChatModeSeparate(t *testing.T) {
	s := newResolutionService(t)
	chat := resolveTestMessage(t, s, "alice", "topic", "agent", "chat")
	user := resolveTestMessage(t, s, "alice", "topic", "agent", "user")
	thread := resolveTestMessage(t, s, "alice", "topic", "agent", "thread")
	require.NotEqual(t, chat.SessionID, user.SessionID)
	require.NotEqual(t, chat.SessionID, thread.SessionID)
	require.NotEqual(t, user.SessionID, thread.SessionID)
	require.Equal(t, chat.SessionID, resolveTestMessage(t, s, "bob", "other-topic", "agent", "chat").SessionID)
}

func TestSessionResolutionKeepsModesSeparate(t *testing.T) {
	for _, firstMode := range []string{"user", "thread"} {
		t.Run(firstMode+" first", func(t *testing.T) {
			s := newResolutionService(t)
			resolveTestMessage(t, s, "alice", "topic", "agent", firstMode)
			user := resolveTestMessage(t, s, "alice", "topic", "agent", "user")
			thread := resolveTestMessage(t, s, "alice", "topic", "agent", "thread")
			require.Empty(t, user.ThreadID)
			require.NotEqual(t, user.SessionID, thread.SessionID)
			require.Equal(t, user.SessionID, resolveTestMessage(
				t, s, "alice", "other-topic", "agent", "user").SessionID)
			require.Equal(t, thread.SessionID, resolveTestMessage(t, s, "alice", "topic", "agent", "thread").SessionID)
			// Platforms without a thread ID retain user-mode continuity.
			require.Equal(t, user.SessionID, resolveTestMessage(t, s, "alice", "", "agent", "thread").SessionID)
		})
	}
}

func TestSessionResolutionIsolatesAgents(t *testing.T) {
	for _, mode := range []string{"user", "thread", "chat"} {
		t.Run(mode, func(t *testing.T) {
			s := newResolutionService(t)
			first := resolveTestMessage(t, s, "alice", "topic", "agent-1", mode)
			second := resolveTestMessage(t, s, "alice", "topic", "agent-2", mode)
			require.NotEqual(t, first.SessionID, second.SessionID)
		})
	}
}

func TestSessionResolutionRecoversConcurrentCreation(t *testing.T) {
	for _, mode := range []string{"user", "thread", "chat"} {
		t.Run(mode, func(t *testing.T) {
			s := newResolutionService(t)
			wantLive := int64(1)
			if mode == "user" {
				thread := resolveTestMessage(t, s, "alice", "old-topic", "agent", "thread")
				// GORM's First orders by primary key. Make the thread the first
				// candidate so an unscoped fallback cannot pass by chance.
				require.NoError(t, s.db.Model(&ChannelSession{}).Where("id = ?", thread.ID).
					Update("id", "000-thread").Error)
				wantLive++
			}
			var winner *ChannelSession
			// Force another request to win between the first request's miss and
			// mapping insert, without depending on goroutine/SQLite lock timing.
			s.sessionService.(*resolutionSessionService).afterCreate = func() {
				winner = resolveTestMessage(t, s, "alice", "topic", "agent", mode)
			}
			got := resolveTestMessage(t, s, "alice", "topic", "agent", mode)
			require.Equal(t, winner.ID, got.ID)
			var liveSessions, liveMappings int64
			require.NoError(t, s.db.Model(&types.Session{}).Count(&liveSessions).Error)
			require.NoError(t, s.db.Model(&ChannelSession{}).Count(&liveMappings).Error)
			require.Equal(t, wantLive, liveSessions, "losing creation must clean up its session")
			require.Equal(t, wantLive, liveMappings)
		})
	}
}
