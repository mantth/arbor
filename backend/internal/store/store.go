package store

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type Store struct {
	db     *gorm.DB
	driver string // "sqlite" or "postgres"
}

func Open(driver, dsn string) (*Store, error) {
	var dialector gorm.Dialector

	switch driver {
	case "sqlite", "":
		driver = "sqlite"
		if dsn != ":memory:" && !strings.HasPrefix(dsn, "file:") {
			dir := filepath.Dir(dsn)
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, fmt.Errorf("create sqlite dir: %w", err)
			}
		}
		dialector = sqlite.Open(dsn)
	case "postgres", "postgresql":
		driver = "postgres"
		dialector = postgres.Open(dsn)
	default:
		return nil, fmt.Errorf("unsupported db driver: %s", driver)
	}

	gdb, err := gorm.Open(dialector, &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
		NowFunc: func() time.Time {
			return time.Now().UTC()
		},
	})
	if err != nil {
		return nil, fmt.Errorf("open gorm db: %w", err)
	}

	sqlDB, err := gdb.DB()
	if err != nil {
		return nil, fmt.Errorf("get underlying sql.DB: %w", err)
	}

	if driver == "sqlite" {
		sqlDB.SetMaxOpenConns(1)
		sqlDB.SetMaxIdleConns(1)
		pragmas := []string{
			"PRAGMA journal_mode = WAL;",
			"PRAGMA foreign_keys = ON;",
			"PRAGMA busy_timeout = 5000;",
			"PRAGMA synchronous = NORMAL;",
		}
		for _, p := range pragmas {
			if err := gdb.Exec(p).Error; err != nil {
				_ = sqlDB.Close()
				return nil, fmt.Errorf("sqlite pragma %q: %w", p, err)
			}
		}
	} else {
		sqlDB.SetMaxOpenConns(25)
		sqlDB.SetMaxIdleConns(5)
		sqlDB.SetConnMaxLifetime(30 * time.Minute)
	}

	if err := gdb.AutoMigrate(
		&TeamModel{},
		&TeamSequenceModel{},
		&TeamRoleModel{},
		&ProjectModel{},
		&SettingModel{},
		&ChatGroupModel{},
		&ChatGroupMemberModel{},
		&AgentModel{},
		&DMSessionModel{},
		&GroupSessionModel{},
		&GroupSessionAgentModel{},
		&FileModel{},
		&MessageModel{},
		&DeliveryModel{},
		&ApprovalModel{},
		&FeedbackModel{},
		&AgentRunModel{},
	); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("gorm auto migrate: %w", err)
	}

	return &Store{db: gdb, driver: driver}, nil
}

func (s *Store) Close() error {
	sqlDB, err := s.db.DB()
	if err != nil {
		return err
	}
	return sqlDB.Close()
}

func (s *Store) Driver() string {
	return s.driver
}

func (s *Store) DB() *gorm.DB {
	return s.db
}
