package auth

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

func TestAuthenticatorsConcurrentCacheHit(t *testing.T) {
	t.Parallel()

	secret := []byte("0123456789abcdef0123456789abcdef")
	token, err := IssueTokenWithOptions(TokenOptions{
		Subject:  "user-concurrent",
		Email:    "user@example.com",
		Name:     "Concurrent User",
		Audience: ConsoleAPIAudience,
		Scope:    "paprika:read",
		TTL:      time.Hour,
		Secret:   secret,
	})
	require.NoError(t, err)

	selfSigned, err := NewSelfSignedAuthenticatorForAudience(secret, ConsoleAPIAudience, "")
	require.NoError(t, err)

	hash, err := bcrypt.GenerateFromPassword([]byte("s3cret-pass"), bcrypt.MinCost)
	require.NoError(t, err)
	basic, err := NewBasicAuthenticator(BasicAuthConfig{
		Username:     "admin",
		PasswordHash: string(hash),
	})
	require.NoError(t, err)

	bearerCtx := ctxWithBearer(token)
	basicReq := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", http.NoBody)
	basicReq.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte("admin:s3cret-pass")))
	basicCtx := WithRequest(context.Background(), basicReq)

	// Warm caches.
	p1, err := selfSigned.Authenticate(bearerCtx)
	require.NoError(t, err)
	require.Equal(t, "user-concurrent", p1.Subject)

	p2, err := basic.Authenticate(basicCtx)
	require.NoError(t, err)
	require.Equal(t, "admin", p2.Subject)

	var wg sync.WaitGroup
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 100 {
				p, authErr := selfSigned.Authenticate(bearerCtx)
				if authErr != nil || p == nil || p.Subject != "user-concurrent" {
					t.Errorf("self-signed concurrent auth failed: p=%v err=%v", p, authErr)
					return
				}
				bp, basicErr := basic.Authenticate(basicCtx)
				if basicErr != nil || bp == nil || bp.Subject != "admin" {
					t.Errorf("basic concurrent auth failed: p=%v err=%v", bp, basicErr)
					return
				}
			}
		}()
	}
	wg.Wait()
}

func BenchmarkSelfSignedAuthenticatorParallel(b *testing.B) {
	secret := []byte("0123456789abcdef0123456789abcdef")
	token, err := IssueTokenWithOptions(TokenOptions{
		Subject:  "bench-user",
		Email:    "bench@example.com",
		Name:     "Bench User",
		Audience: ConsoleAPIAudience,
		Scope:    "paprika:read",
		TTL:      time.Hour,
		Secret:   secret,
	})
	if err != nil {
		b.Fatal(err)
	}
	authenticator, err := NewSelfSignedAuthenticatorForAudience(secret, ConsoleAPIAudience, "")
	if err != nil {
		b.Fatal(err)
	}
	ctx := ctxWithBearer(token)
	if _, err := authenticator.Authenticate(ctx); err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			p, authErr := authenticator.Authenticate(ctx)
			if authErr != nil || p == nil {
				b.Fatalf("authenticate failed: %v", authErr)
			}
		}
	})
}

func BenchmarkBasicAuthenticatorParallel(b *testing.B) {
	hash, err := bcrypt.GenerateFromPassword([]byte("bench-pass"), bcrypt.MinCost)
	if err != nil {
		b.Fatal(err)
	}
	authenticator, err := NewBasicAuthenticator(BasicAuthConfig{
		Username:     "bench-admin",
		PasswordHash: string(hash),
	})
	if err != nil {
		b.Fatal(err)
	}
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", http.NoBody)
	req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte("bench-admin:bench-pass")))
	ctx := WithRequest(context.Background(), req)
	if _, err := authenticator.Authenticate(ctx); err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			p, authErr := authenticator.Authenticate(ctx)
			if authErr != nil || p == nil {
				b.Fatalf("authenticate failed: %v", authErr)
			}
		}
	})
}
