package config

import (
	"os"
	"strconv"
	"time"
)

type Config struct {
	Addr             string
	DBDriver         string // "sqlite" or "postgres"
	DatabaseURL      string
	RedisURL         string
	StorageDir       string
	AdminToken       string
	FrontendDistDir  string
	LeaseTimeout     time.Duration
	OnlineTTL        time.Duration
	RunRetentionDays int
	RunMaxPerTeam    int
	MCPPort          int
}

func Load() Config {
	driver := getEnv("DB_DRIVER", "")
	dbURL := getEnv("DATABASE_URL", "")

	if driver == "" {
		if dbURL != "" && (len(dbURL) >= 8 && (dbURL[:8] == "postgres" || dbURL[:10] == "postgresql")) {
			driver = "postgres"
		} else {
			driver = "sqlite"
		}
	}
	if dbURL == "" && driver == "sqlite" {
		dbURL = getEnv("SQLITE_PATH", "./data/arbor.db")
	}

	leaseSec := getEnvInt("DELIVERY_LEASE_SECONDS", 300)
	onlineSec := getEnvInt("AGENT_ONLINE_TTL_SECONDS", 45)
	runRetentionDays := getEnvNonNegativeInt("ARBOR_RUN_RETENTION_DAYS", 14)
	runMaxPerTeam := getEnvNonNegativeInt("ARBOR_RUN_MAX_PER_TEAM", 200)
	mcpPort := getEnvNonNegativeInt("ARBOR_MCP_PORT", 0)

	return Config{
		Addr:             getEnv("ARBOR_ADDR", ":8080"),
		DBDriver:         driver,
		DatabaseURL:      dbURL,
		RedisURL:         getEnv("REDIS_URL", ""),
		StorageDir:       getEnv("ARBOR_STORAGE_DIR", "./data/files"),
		AdminToken:       getEnv("ARBOR_ADMIN_TOKEN", "arbor-commander-dev"),
		FrontendDistDir:  getEnv("ARBOR_FRONTEND_DIST", "../frontend/dist"),
		LeaseTimeout:     time.Duration(leaseSec) * time.Second,
		OnlineTTL:        time.Duration(onlineSec) * time.Second,
		RunRetentionDays: runRetentionDays,
		RunMaxPerTeam:    runMaxPerTeam,
		MCPPort:          mcpPort,
	}
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func getEnvInt(key string, fallback int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return fallback
}

func getEnvNonNegativeInt(key string, fallback int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			return n
		}
	}
	return fallback
}
