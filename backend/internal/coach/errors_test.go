package coach

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestErrorAttribute(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		err       error
		key, want string
	}{
		{"database error with a SQLSTATE", &pgconn.PgError{Code: "23505", Message: "duplicate key value of alice@example.com"}, "sqlstate", "23505"},
		{"letters are valid in a SQLSTATE", &pgconn.PgError{Code: "P0001"}, "sqlstate", "P0001"},
		{"wrapped database error", fmt.Errorf("write: %w", &pgconn.PgError{Code: "40001"}), "sqlstate", "40001"},
		{"empty code", &pgconn.PgError{Code: "", Message: "secret"}, "class", "other"},
		{"lowercase code", &pgconn.PgError{Code: "23a05"}, "class", "other"},
		{"too long a code", &pgconn.PgError{Code: "230505"}, "class", "other"},
		{"code carrying text", &pgconn.PgError{Code: "ERR: user 42 weighs 80 kg"}, "class", "other"},
		{"code with a line break", &pgconn.PgError{Code: "2350\n"}, "class", "other"},
		{"deadline", context.DeadlineExceeded, "class", "timeout"},
		{"wrapped deadline", fmt.Errorf("read: %w", context.DeadlineExceeded), "class", "timeout"},
		{"canceled", context.Canceled, "class", "canceled"},
		{"wrapped canceled", fmt.Errorf("read: %w", context.Canceled), "class", "canceled"},
		{"invalid code with a deadline behind it", errors.Join(&pgconn.PgError{Code: "bad"}, context.DeadlineExceeded), "class", "timeout"},
		{"other", errors.New("password=hunter2"), "class", "other"},
		{"nil", nil, "class", "other"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := ErrorAttribute(tc.err)
			if got.Key != tc.key || got.Value.String() != tc.want {
				t.Fatalf("attribute = %s=%s, want %s=%s", got.Key, got.Value, tc.key, tc.want)
			}
		})
	}
}

func TestSafeErrorNilStaysNil(t *testing.T) {
	t.Parallel()
	if err := SafeError(nil); err != nil {
		t.Fatalf("SafeError(nil) = %v", err)
	}
}

func TestSafeErrorTextNeverContainsTheCause(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"other", errors.New("insert for alice@example.com: weight 81.5 kg"), "coach operation failed (class=other)"},
		{"database", &pgconn.PgError{Code: "23505", Message: "key (email)=(alice@example.com) exists", Detail: "weight 81.5"}, "coach operation failed (sqlstate=23505)"},
		{"database with text for a code", &pgconn.PgError{Code: "alice@example.com"}, "coach operation failed (class=other)"},
		{"deadline", fmt.Errorf("user alice: %w", context.DeadlineExceeded), "coach operation failed (class=timeout)"},
		{"canceled", fmt.Errorf("user alice: %w", context.Canceled), "coach operation failed (class=canceled)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := SafeError(tc.err).Error()
			if got != tc.want {
				t.Fatalf("text = %q, want %q", got, tc.want)
			}
			for _, secret := range []string{"alice", "81.5", "weight", "email"} {
				if strings.Contains(got, secret) {
					t.Fatalf("text %q contains %q from the cause", got, secret)
				}
			}
			if got := fmt.Sprintf("%v %+v %s", SafeError(tc.err), SafeError(tc.err), SafeError(tc.err)); strings.Contains(got, "alice") {
				t.Fatalf("formatted error leaks the cause: %q", got)
			}
		})
	}
}

func TestSafeErrorKeepsTheCauseReachableForRetryClassification(t *testing.T) {
	t.Parallel()
	pg := &pgconn.PgError{Code: "40001", Message: "could not serialize"}
	err := fmt.Errorf("drain: %w", SafeError(fmt.Errorf("write: %w", pg)))
	var got *pgconn.PgError
	if !errors.As(err, &got) || got != pg {
		t.Fatal("errors.As does not reach the database error")
	}
	if !errors.Is(SafeError(context.DeadlineExceeded), context.DeadlineExceeded) {
		t.Fatal("errors.Is does not reach the deadline")
	}
	if errors.Is(SafeError(context.DeadlineExceeded), context.Canceled) {
		t.Fatal("errors.Is matches an unrelated cause")
	}
	sentinel := errors.New("sentinel")
	if !errors.Is(SafeError(sentinel), sentinel) {
		t.Fatal("errors.Is does not reach a plain cause")
	}
}
