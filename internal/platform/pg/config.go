package pg

import (
	"cmp"
	"errors"
	"os"
	"strconv"
	"strings"
)

// Settings holds the inputs for Open and OpenVerified. DatabaseURL may
// contain credentials. Never log the whole struct.
type Settings struct {
	DatabaseURL string
	MaxConns    int32
}

// LoadSettings requires DATABASE_URL and reads DB_MAX_CONNS in decimal
// (1–1024, default 10). The pool validates the DSN when it opens.
func LoadSettings() (Settings, error) {
	dsn := os.Getenv("DATABASE_URL")
	if strings.TrimSpace(dsn) == "" {
		return Settings{}, errors.New("DATABASE_URL is required")
	}
	n, err := strconv.ParseInt(cmp.Or(os.Getenv("DB_MAX_CONNS"), "10"), 10, 32)
	if err != nil || n < 1 || n > 1024 {
		return Settings{}, errors.New("DB_MAX_CONNS must be between 1 and 1024")
	}
	return Settings{DatabaseURL: dsn, MaxConns: int32(n)}, nil
}
