package middleware

import (
	"context"
	"errors"
	"fmt"
	"strings"

	fbauth "firebase.google.com/go/v4/auth"
)

// VerifiedClaims represents the trusted identity claims extracted from a verified Firebase ID Token.
type VerifiedClaims struct {
	FirebaseUID   string
	EmailVerified bool
}

// TokenVerifier verifies a raw bearer token and returns the extracted identity claims.
type TokenVerifier interface {
	Verify(ctx context.Context, rawToken string) (*VerifiedClaims, error)
}

// FirebaseTokenClient abstracts the Firebase Admin SDK token verification methods for testability.
type FirebaseTokenClient interface {
	VerifyIDToken(ctx context.Context, idToken string) (*fbauth.Token, error)
	VerifyIDTokenAndCheckRevoked(ctx context.Context, idToken string) (*fbauth.Token, error)
}

var (
	errEmptyToken          = errors.New("empty token")
	errMissingFirebaseUID  = errors.New("missing firebase uid")
	errProjectMismatch     = errors.New("firebase project mismatch")
	errInvalidTokenPayload = errors.New("invalid firebase token payload")
)

// FirebaseTokenVerifier verifies Firebase ID Tokens using the Firebase Admin SDK.
type FirebaseTokenVerifier struct {
	client            FirebaseTokenClient
	expectedProjectID string
	checkRevoked      bool
}

// NewFirebaseTokenVerifier creates a verifier backed by a reusable Firebase Auth client.
// When checkRevoked is true, every verification performs an additional Firebase Auth backend
// check (VerifyIDTokenAndCheckRevoked), which adds network latency and quota usage per request.
func NewFirebaseTokenVerifier(client FirebaseTokenClient, expectedProjectID string, checkRevoked bool) *FirebaseTokenVerifier {
	return &FirebaseTokenVerifier{
		client:            client,
		expectedProjectID: strings.TrimSpace(expectedProjectID),
		checkRevoked:      checkRevoked,
	}
}

// Verify validates the Firebase ID Token signature, expiration, issuer, audience/project,
// and extracts the authoritative Firebase UID and email_verified claim.
func (v *FirebaseTokenVerifier) Verify(ctx context.Context, rawToken string) (*VerifiedClaims, error) {
	if v == nil || v.client == nil {
		return nil, errors.New("firebase verifier is not initialized")
	}

	tokenStr := strings.TrimSpace(rawToken)
	if tokenStr == "" {
		return nil, errEmptyToken
	}

	var (
		tok *fbauth.Token
		err error
	)
	if v.checkRevoked {
		tok, err = v.client.VerifyIDTokenAndCheckRevoked(ctx, tokenStr)
	} else {
		tok, err = v.client.VerifyIDToken(ctx, tokenStr)
	}
	if err != nil {
		return nil, fmt.Errorf("firebase token verification failed: %w", err)
	}
	if tok == nil {
		return nil, errInvalidTokenPayload
	}

	uid := strings.TrimSpace(tok.UID)
	if uid == "" {
		return nil, errMissingFirebaseUID
	}

	if v.expectedProjectID != "" {
		expectedIssuer := "https://securetoken.google.com/" + v.expectedProjectID
		if tok.Audience != v.expectedProjectID || tok.Issuer != expectedIssuer {
			return nil, fmt.Errorf("%w: aud=%q iss=%q", errProjectMismatch, tok.Audience, tok.Issuer)
		}
	}

	// Only trust the top-level signed email_verified claim; fail closed when absent or non-boolean.
	emailVerified := false
	if tok.Claims != nil {
		if verified, ok := tok.Claims["email_verified"].(bool); ok {
			emailVerified = verified
		}
	}

	return &VerifiedClaims{
		FirebaseUID:   uid,
		EmailVerified: emailVerified,
	}, nil
}
