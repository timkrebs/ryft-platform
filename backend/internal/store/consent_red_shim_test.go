package store

import (
	"context"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
)

// Temporary: the regression tests of Codex's review on #276 against the code before the fix (5babc75), which has
// no GrantConsentSeen; it is the old GrantConsent, which ignores what the request saw. Removed by the fix commit.
func (s *Store) GrantConsentSeen(ctx context.Context, userID uuid.UUID, policyVersion string, appVersion *string, _ *model.Consent) (bool, error) {
	return false, s.GrantConsent(ctx, userID, policyVersion, appVersion)
}
