package domains_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-shiori/shiori/internal/model"
	"github.com/go-shiori/shiori/internal/testutil"
	"github.com/golang-jwt/jwt/v5"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"
)

// TestAuthDomainPasswordChangeRevokesTokens covers the whole token revocation
// lifecycle with fixed accounts:
//   - profile-only updates (no password) keep existing tokens valid,
//   - a password change revokes every token issued before it while tokens
//     issued afterwards work,
//   - the revocation survives a service restart because it is persisted,
//   - changing one account's password never affects another account's tokens.
func TestAuthDomainPasswordChangeRevokesTokens(t *testing.T) {
	ctx := context.Background()
	logger := logrus.New()

	// Use a database file with a known path so a second dependencies instance
	// can reopen it later, simulating a service restart.
	dbPath := filepath.Join(t.TempDir(), "shiori.db")
	_, deps := testutil.GetTestConfigurationAndDependenciesWithDBPath(t, ctx, logger, dbPath)
	authDomain := deps.Domains().Auth()

	// Two fixed accounts: the one changing its password and an unrelated one.
	alice, err := deps.Domains().Accounts().CreateAccount(ctx, model.AccountDTO{
		Username: "alice",
		Password: "alice-pass",
	})
	require.NoError(t, err)
	bob, err := deps.Domains().Accounts().CreateAccount(ctx, model.AccountDTO{
		Username: "bob",
		Password: "bob-pass",
	})
	require.NoError(t, err)

	// Two tokens previously issued for alice, plus one for bob. The new token
	// issued after alice's password change is kept around to prove it survives
	// a restart.
	var newAliceToken string
	aliceTokenOne, err := authDomain.CreateTokenForAccount(alice, time.Now().Add(time.Hour))
	require.NoError(t, err)
	aliceTokenTwo, err := authDomain.CreateTokenForAccount(alice, time.Now().Add(2*time.Hour))
	require.NoError(t, err)
	bobToken, err := authDomain.CreateTokenForAccount(bob, time.Now().Add(time.Hour))
	require.NoError(t, err)

	// All three are accepted before any password change.
	account, err := authDomain.CheckToken(ctx, aliceTokenOne)
	require.NoError(t, err)
	require.Equal(t, alice.ID, account.ID)
	account, err = authDomain.CheckToken(ctx, aliceTokenTwo)
	require.NoError(t, err)
	require.Equal(t, alice.ID, account.ID)
	account, err = authDomain.CheckToken(ctx, bobToken)
	require.NoError(t, err)
	require.Equal(t, bob.ID, account.ID)

	t.Run("profile update without password keeps tokens valid", func(t *testing.T) {
		_, err := deps.Domains().Accounts().UpdateAccount(ctx, model.AccountDTO{
			ID:       alice.ID,
			Username: "alice-renamed",
			Config: &model.UserConfig{
				Theme: "dark",
			},
		})
		require.NoError(t, err)

		// Existing tokens must survive a non-password update.
		account, err := authDomain.CheckToken(ctx, aliceTokenOne)
		require.NoError(t, err)
		require.Equal(t, alice.ID, account.ID)
		require.Equal(t, "alice-renamed", account.Username)

		// The verification must return the current database state, not the
		// snapshot embedded in the token (which still carries the old name).
		account, err = authDomain.CheckToken(ctx, aliceTokenTwo)
		require.NoError(t, err)
		require.Equal(t, "alice-renamed", account.Username)
	})

	t.Run("password change revokes previous tokens but not other accounts", func(t *testing.T) {
		_, err := deps.Domains().Accounts().UpdateAccount(ctx, model.AccountDTO{
			ID:       alice.ID,
			Password: "alice-new-pass",
		})
		require.NoError(t, err)

		// Both previously issued tokens are now revoked even though they have
		// not reached their expiration time.
		account, err := authDomain.CheckToken(ctx, aliceTokenOne)
		require.Error(t, err)
		require.Nil(t, account)
		account, err = authDomain.CheckToken(ctx, aliceTokenTwo)
		require.Error(t, err)
		require.Nil(t, account)

		// Bob's session is completely unaffected.
		account, err = authDomain.CheckToken(ctx, bobToken)
		require.NoError(t, err)
		require.Equal(t, bob.ID, account.ID)

		// A token issued after the password change (e.g. through a new login)
		// works normally.
		updatedAlice, err := deps.Domains().Accounts().GetAccountByUsername(ctx, "alice-renamed")
		require.NoError(t, err)
		newAliceToken, err = authDomain.CreateTokenForAccount(updatedAlice, time.Now().Add(time.Hour))
		require.NoError(t, err)

		account, err = authDomain.CheckToken(ctx, newAliceToken)
		require.NoError(t, err)
		require.Equal(t, alice.ID, account.ID)
	})

	t.Run("revocation survives a service restart", func(t *testing.T) {
		// Reopen the same database file with brand new dependencies, exactly
		// like a fresh process starting up.
		restartedDeps := testutil.GetTestDependenciesFromDatabasePath(t, ctx, logger, dbPath)
		restartedAuth := restartedDeps.Domains().Auth()

		// Old tokens remain rejected after the restart...
		account, err := restartedAuth.CheckToken(ctx, aliceTokenOne)
		require.Error(t, err)
		require.Nil(t, account)
		account, err = restartedAuth.CheckToken(ctx, aliceTokenTwo)
		require.Error(t, err)
		require.Nil(t, account)

		// ...while the other account's token and the token issued after the
		// password change still validate against the persisted state.
		account, err = restartedAuth.CheckToken(ctx, bobToken)
		require.NoError(t, err)
		require.Equal(t, bob.ID, account.ID)

		account, err = restartedAuth.CheckToken(ctx, newAliceToken)
		require.NoError(t, err)
		require.Equal(t, alice.ID, account.ID)
	})

	t.Run("token embedding a stale account snapshot cannot bypass revocation", func(t *testing.T) {
		// Forge a structurally valid token whose embedded account snapshot
		// claims token_version 0, the value before the password change.
		// Signature and expiration checks still run first; the database-backed
		// version comparison is what must reject it afterwards.
		storedAlice, _, err := deps.Database().GetAccount(ctx, alice.ID)
		require.NoError(t, err)
		require.Greater(t, storedAlice.TokenVersion, 0)

		staleDTO := storedAlice.ToDTO()
		staleDTO.TokenVersion = 0
		token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
			"account":       staleDTO,
			"token_version": 0,
			"exp":           time.Now().Add(time.Hour).UTC().Unix(),
		}).SignedString(deps.Config().Http.SecretKey)
		require.NoError(t, err)

		account, err := authDomain.CheckToken(ctx, token)
		require.Error(t, err)
		require.Nil(t, account)
	})
}
