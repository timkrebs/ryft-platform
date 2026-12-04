package coach

import (
	"context"
	"errors"
	"log/slog"
	"regexp"

	"github.com/jackc/pgx/v5/pgconn"
)

var sqlState = regexp.MustCompile(`^[0-9A-Z]{5}$`)

// ErrorAttribute allows only a database code or a fixed failure class into logs.
func ErrorAttribute(err error) slog.Attr {
	var pgErr *pgconn.PgError
	switch {
	case errors.As(err, &pgErr) && sqlState.MatchString(pgErr.Code):
		return slog.String("sqlstate", pgErr.Code)
	case errors.Is(err, context.DeadlineExceeded):
		return slog.String("class", "timeout")
	case errors.Is(err, context.Canceled):
		return slog.String("class", "canceled")
	default:
		return slog.String("class", "other")
	}
}

type safeError struct{ cause error }

func (e safeError) Error() string {
	return "coach operation failed (" + ErrorAttribute(e.cause).String() + ")"
}
func (e safeError) Unwrap() error { return e.cause }

// SafeError preserves the cause for retry classification while keeping details out of its text.
func SafeError(err error) error {
	if err == nil {
		return nil
	}
	return safeError{err}
}
