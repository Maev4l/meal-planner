package handlers

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/lestrrat-go/jwx/v3/jwa"
	"github.com/lestrrat-go/jwx/v3/jwt"
)

func signedToken(t *testing.T, approved bool) string {
	t.Helper()
	tok := jwt.New()
	_ = tok.Set("custom:Id", "U1")
	_ = tok.Set("cognito:username", "user-1")
	approvedStr := "false"
	if approved {
		approvedStr = "true"
	}
	_ = tok.Set("custom:Approved", approvedStr)
	signed, err := jwt.Sign(tok, jwt.WithKey(jwa.HS256(), []byte("test-secret")))
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	return string(signed)
}

func runMiddleware(mw gin.HandlerFunc, authHeader string) *httptest.ResponseRecorder {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/x", mw, func(c *gin.Context) { c.Status(http.StatusOK) })
	req := httptest.NewRequest(http.MethodGet, "/x", nil)
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestRequireApproved_BlocksUnapproved(t *testing.T) {
	if w := runMiddleware(RequireApproved(), signedToken(t, false)); w.Code != http.StatusForbidden {
		t.Fatalf("want 403, got %d", w.Code)
	}
}

func TestRequireApproved_AllowsApproved(t *testing.T) {
	if w := runMiddleware(RequireApproved(), signedToken(t, true)); w.Code != http.StatusOK {
		t.Fatalf("want 200, got %d", w.Code)
	}
}

func TestRequireAuthenticated_AllowsUnapproved(t *testing.T) {
	if w := runMiddleware(RequireAuthenticated(), signedToken(t, false)); w.Code != http.StatusOK {
		t.Fatalf("want 200 (approval not required), got %d", w.Code)
	}
}

func signClaims(t *testing.T, claims map[string]any) string {
	t.Helper()
	tok := jwt.New()
	for k, v := range claims {
		if err := tok.Set(k, v); err != nil {
			t.Fatalf("set %s: %v", k, err)
		}
	}
	signed, err := jwt.Sign(tok, jwt.WithKey(jwa.HS256(), []byte("test-secret")))
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	return string(signed)
}

func TestParseAuthHeader_ReadsClaims(t *testing.T) {
	info := parseAuthHeader(signClaims(t, map[string]any{
		"custom:Id":        "U1",
		"cognito:username": "user-1",
		"name":             "Alice",
		"custom:Approved":  "true",
	}))
	if info.userId != "U1" || info.userName != "user-1" || info.name != "Alice" || !info.approved {
		t.Fatalf("unexpected token info: %+v", *info)
	}
}

// The display name falls back to the login username when Cognito has no 'name'.
func TestParseAuthHeader_NameFallsBackToUsername(t *testing.T) {
	info := parseAuthHeader(signClaims(t, map[string]any{"cognito:username": "user-1"}))
	if info.name != "user-1" {
		t.Fatalf("want name user-1, got %q", info.name)
	}
}

// custom:Approved may be encoded as a JSON boolean rather than a string.
func TestParseAuthHeader_ApprovedAsBoolean(t *testing.T) {
	if info := parseAuthHeader(signClaims(t, map[string]any{"custom:Approved": true})); !info.approved {
		t.Fatal("want approved for boolean true claim")
	}
}

func TestParseAuthHeader_UnreadableTokenIsUnapproved(t *testing.T) {
	info := parseAuthHeader("not-a-jwt")
	if info.approved || info.userId != "" {
		t.Fatalf("want empty unapproved identity, got %+v", *info)
	}
	if w := runMiddleware(RequireApproved(), "not-a-jwt"); w.Code != http.StatusForbidden {
		t.Fatalf("want 403, got %d", w.Code)
	}
}
