package domains_test

import (
	"context"
	"testing"
	"time"

	"github.com/go-shiori/shiori/internal/model"
	"github.com/go-shiori/shiori/internal/testutil"
	"github.com/golang-jwt/jwt/v5"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"
)

// TestAuthDomainLegacyTokenWithoutVersionClaim ensures tokens issued before
// the revocation feature (no token_version claim) still parse and map to
// version 0, matching a fresh account's persisted version.
func TestAuthDomainLegacyTokenWithoutVersionClaim(t *testing.T) {
	ctx := context.Background()
	logger := logrus.New()
	_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)

	account, err := deps.Domains().Accounts().CreateAccount(ctx, model.AccountDTO{
		Username: "legacy-token-user",
		Password: "legacy-pass",
	})
	require.NoError(t, err)
	require.Zero(t, account.TokenVersion)

	// Hand-craft a token in the pre-feature format: account + exp only.
	legacyToken, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"account": account,
		"exp":     time.Now().Add(time.Hour).UTC().Unix(),
	}).SignedString(deps.Config().Http.SecretKey)
	require.NoError(t, err)

	got, err := deps.Domains().Auth().CheckToken(ctx, legacyToken)
	require.NoError(t, err)
	require.Equal(t, account.ID, got.ID)

	// After a password change the same legacy token must be rejected, proving
	// the version comparison runs even when the claim was originally absent.
	_, err = deps.Domains().Accounts().UpdateAccount(ctx, model.AccountDTO{
		ID:       account.ID,
		Password: "rotated-pass",
	})
	require.NoError(t, err)

	got, err = deps.Domains().Auth().CheckToken(ctx, legacyToken)
	require.Error(t, err)
	require.Nil(t, got)
}
