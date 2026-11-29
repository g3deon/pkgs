package logger

import (
	"io"
	"log/slog"
	"strings"

	"go.g3deon.com/pkgs/fault"
)

// Config is the logger's section of a program's configuration; config fills it.
type Config struct {
	Level  string `env:"LOG_LEVEL" yaml:"level" default:"info" options:"trace,debug,info,warn,error"`
	Format string `env:"LOG_FORMAT" yaml:"format" default:"json" options:"json,pretty"`
}

// New builds the program's logger writing to w. The zero Config is a working info-level JSON logger.
// An unknown level or format is a fault, not a fallback, so a typo in a setting stops startup.
func New(w io.Writer, cfg Config) (*slog.Logger, error) {
	level, ok := parseLevel(cfg.Level)
	if !ok {
		return nil, fault.New(ErrUnknownLevel, "level", cfg.Level)
	}

	switch strings.ToLower(strings.TrimSpace(cfg.Format)) {
	case "json", "":
		return slog.New(slog.NewJSONHandler(w, &slog.HandlerOptions{Level: level, ReplaceAttr: replaceAttr})), nil
	case "pretty":
		return slog.New(newPrettyHandler(w, level)), nil
	}
	return nil, fault.New(ErrUnknownFormat, "format", cfg.Format)
}
