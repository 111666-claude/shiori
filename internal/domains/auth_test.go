package domains_test

import (
	"context"
	"testing"
	"time"

	"github.com/go-shiori/shiori/internal/domains"
	"github.com/go-shiori/shiori/internal/model"
	"github.com/go-shiori/shiori/internal/testutil"
	"github.com/golang-jwt/jwt/v5"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"
)

func TestAuthDomainCheckToken(t *testing.T) {
	ctx := context.TODO()
	logger := logrus.New()
	_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)
	domain := domains.NewAuthDomain(deps)

	// Tokens are verified against the persisted account, so the account must
	// actually exist in the database.
	account, err := deps.Domains().Accounts().CreateAccount(ctx, model.AccountDTO{
		Username: "token-user",
		Password: "token-pass",
	})
	require.NoError(t, err)

	t.Run("valid token", func(t *testing.T) {
		// Create a valid token
		token, err := domain.CreateTokenForAccount(
			account,
			time.Now().Add(time.Hour*1),
		)
		require.NoError(t, err)

		acc, err := domain.CheckToken(ctx, token)
		require.NoError(t, err)
		require.NotNil(t, acc)
		require.Equal(t, account.ID, acc.ID)
		require.Equal(t, account.Username, acc.Username)
	})

	t.Run("expired token", func(t *testing.T) {
		// Create an expired token
		token, err := domain.CreateTokenForAccount(
			account,
			time.Now().Add(time.Hour*-1),
		)
		require.NoError(t, err)

		acc, err := domain.CheckToken(ctx, token)
		require.Error(t, err)
		require.Nil(t, acc)
	})

	t.Run("invalid token", func(t *testing.T) {
		claims, err := domain.CheckToken(ctx, "invalid-token")
		require.Error(t, err)
		require.Nil(t, claims)
	})

	t.Run("token for deleted account", func(t *testing.T) {
		deletedAccount, err := deps.Domains().Accounts().CreateAccount(ctx, model.AccountDTO{
			Username: "deleted-user",
			Password: "deleted-pass",
		})
		require.NoError(t, err)

		token, err := domain.CreateTokenForAccount(deletedAccount, time.Now().Add(time.Hour))
		require.NoError(t, err)

		require.NoError(t, deps.Domains().Accounts().DeleteAccount(ctx, int(deletedAccount.ID)))

		acc, err := domain.CheckToken(ctx, token)
		require.Error(t, err)
		require.Nil(t, acc)
	})

	t.Run("token embeds the current token version", func(t *testing.T) {
		token, err := domain.CreateTokenForAccount(account, time.Now().Add(time.Hour))
		require.NoError(t, err)

		parsed, _, err := jwt.NewParser().ParseUnverified(token, jwt.MapClaims{})
		require.NoError(t, err)

		claims, ok := parsed.Claims.(jwt.MapClaims)
		require.True(t, ok)
		require.Equal(t, float64(account.TokenVersion), claims["token_version"])
	})

	t.Run("nil account", func(t *testing.T) {
		token, err := domain.CreateTokenForAccount(nil, time.Now().Add(time.Hour))
		require.Error(t, err)
		require.Empty(t, token)
		require.Contains(t, err.Error(), "account is nil")
	})
}

func TestAuthDomainCheckTokenInvalidMethod(t *testing.T) {
	ctx := context.TODO()
	logger := logrus.New()
	_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)
	domain := domains.NewAuthDomain(deps)

	// Create a token with an unsupported signing method
	account, err := deps.Domains().Accounts().CreateAccount(ctx, model.AccountDTO{
		Username: "invalid-method-user",
		Password: "invalid-method-pass",
	})
	require.NoError(t, err)
	claims := jwt.MapClaims{
		"account":       account,
		"token_version": account.TokenVersion,
		"exp":           time.Now().Add(time.Hour).UTC().Unix(),
	}
	token := jwt.NewWithClaims(jwt.SigningMethodNone, claims)
	tokenString, err := token.SignedString(jwt.UnsafeAllowNoneSignatureType)
	require.NoError(t, err)

	// Try to verify the token
	acc, err := domain.CheckToken(ctx, tokenString)
	require.Error(t, err)
	require.Nil(t, acc)
	require.Contains(t, err.Error(), "unexpected signing method")
}

func TestAuthDomainGetAccountFromCredentials(t *testing.T) {
	ctx := context.TODO()
	logger := logrus.New()
	_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)
	domain := domains.NewAuthDomain(deps)

	_, err := deps.Domains().Accounts().CreateAccount(ctx, model.AccountDTO{
		Username: "test",
		Password: "test",
	})
	require.NoError(t, err)

	t.Run("valid credentials", func(t *testing.T) {
		acc, err := domain.GetAccountFromCredentials(ctx, "test", "test")
		require.NoError(t, err)
		require.NotNil(t, acc)
		require.Equal(t, "test", acc.Username)
	})

	t.Run("invalid credentials", func(t *testing.T) {
		acc, err := domain.GetAccountFromCredentials(ctx, "test", "invalid")
		require.Error(t, err)
		require.Nil(t, acc)
	})

	t.Run("invalid username", func(t *testing.T) {
		acc, err := domain.GetAccountFromCredentials(ctx, "nope", "invalid")
		require.Error(t, err)
		require.Nil(t, acc)
	})
}

func TestAuthDomainCreateTokenForAccount(t *testing.T) {
	ctx := context.TODO()
	logger := logrus.New()
	_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)
	domain := domains.NewAuthDomain(deps)

	account, err := deps.Domains().Accounts().CreateAccount(ctx, model.AccountDTO{
		Username: "create-token-user",
		Password: "create-token-pass",
	})
	require.NoError(t, err)

	t.Run("valid account", func(t *testing.T) {
		token, err := domain.CreateTokenForAccount(account, time.Now().Add(time.Hour))
		require.NoError(t, err)
		require.NotEmpty(t, token)

		got, err := domain.CheckToken(ctx, token)
		require.NoError(t, err)
		require.Equal(t, account.ID, got.ID)
	})

	t.Run("nil account", func(t *testing.T) {
		token, err := domain.CreateTokenForAccount(nil, time.Now().Add(time.Hour))
		require.Error(t, err)
		require.Empty(t, token)
		require.Contains(t, err.Error(), "account is nil")
	})
}
