package handlers

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/lestrrat-go/jwx/v3/jwt"
	"github.com/rs/zerolog/log"
	"isnan.eu/meal-planner/functions/api/internal/core/domain"
)

type tokenInfo struct {
	userId   string
	userName string // cognito:username (login id / email)
	name     string // display name (Cognito 'name' attribute); falls back to userName
	approved bool
}

// claimString reads a claim as a string. Cognito custom attributes can arrive
// as JSON strings or booleans ("custom:Approved"), so any type is accepted and
// formatted, rather than asserting a string and silently losing a bool.
func claimString(token jwt.Token, name string) (string, bool) {
	var v any
	if err := token.Get(name, &v); err != nil {
		return "", false
	}
	return fmt.Sprintf("%v", v), true
}

func parseAuthHeader(raw string) *tokenInfo {

	var info tokenInfo

	// The signature and expiry are already checked at the edge by the API Gateway
	// JWT authorizer, and the Lambda holds no Cognito key: jwt.Parse would reject
	// every token for lack of one, so the claims are only decoded here.
	token, err := jwt.ParseInsecure([]byte(raw))
	if err != nil {
		// An unreadable token yields an empty, unapproved identity: the caller is
		// refused instead of the handler dereferencing a nil token.
		log.Warn().Err(err).Msg("Could not parse the Authorization token.")
		return &info
	}

	// User ID from custom:Id claim (no normalization needed)
	if id, ok := claimString(token, "custom:Id"); ok {
		info.userId = id
	}

	if username, ok := claimString(token, "cognito:username"); ok {
		info.userName = username
	}

	// Display name from the 'name' claim (Cognito name attribute). Used when
	// recording a member's name (create group / redeem invite); falls back to
	// the login username if absent — mirrors the web client's
	// `payload.name || payload['cognito:username']`.
	if name, ok := claimString(token, "name"); ok {
		info.name = name
	}
	if info.name == "" {
		info.name = info.userName
	}

	// Check if user is approved
	if approved, ok := claimString(token, "custom:Approved"); ok {
		info.approved = approved == "true"
	}

	return &info
}

// abortWithServiceError maps service sentinel errors to HTTP status codes.
func abortWithServiceError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, domain.ErrForbidden):
		c.JSON(http.StatusForbidden, gin.H{"message": "Forbidden."})
	case errors.Is(err, domain.ErrNotFound), errors.Is(err, domain.ErrExpired):
		c.JSON(http.StatusNotFound, gin.H{"message": "Not found."})
	case errors.Is(err, domain.ErrConflict), errors.Is(err, domain.ErrSoleAdmin):
		c.JSON(http.StatusConflict, gin.H{"message": err.Error()})
	default:
		c.JSON(http.StatusInternalServerError, gin.H{"message": "Internal error."})
	}
}

// RequireApproved is a middleware that rejects requests from unapproved users
func RequireApproved() gin.HandlerFunc {
	return func(c *gin.Context) {
		info := parseAuthHeader(c.Request.Header.Get("Authorization"))

		if !info.approved {
			log.Warn().Msgf("Unapproved user '%s' attempted to access API.", info.userName)
			c.JSON(http.StatusForbidden, gin.H{
				"message": "User not approved.",
			})
			c.Abort()
			return
		}

		c.Next()
	}
}

// RequireAuthenticated allows any caller through WITHOUT the approval check.
// Used only by the invite lookup/redeem endpoints so an unapproved invitee can
// redeem (and thereby earn approval). Authentication itself is still enforced at
// the edge by the API Gateway JWT authorizer — a tokenless request never reaches
// the Lambda. This is intentionally a pass-through that documents that intent.
func RequireAuthenticated() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Next()
	}
}
