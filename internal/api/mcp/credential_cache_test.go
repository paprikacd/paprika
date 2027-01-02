package mcp

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/benebsworth/paprika/internal/api/auth"
)

func TestInternalCredentialCacheReusesAndIsolatesIdentity(t *testing.T) {
	t.Parallel()
	srv := newTestServer(t)

	p1 := &auth.Principal{
		Subject:       "alice",
		Email:         "alice@example.com",
		EmailVerified: true,
		Name:          "Alice",
		Groups:        []string{"ops", "dev"},
		Agent:         "claude-code",
	}
	first, err := srv.mintConsoleCredential(p1)
	require.NoError(t, err)
	second, err := srv.mintConsoleCredential(p1)
	require.NoError(t, err)
	require.Equal(t, first, second, "identical principal within refresh window should reuse internal credential")

	// Distinct group lists must never collide.
	pEmptyGroups := *p1
	pEmptyGroups.Groups = []string{}
	tokEmpty, err := srv.mintConsoleCredential(&pEmptyGroups)
	require.NoError(t, err)
	require.NotEqual(t, first, tokEmpty)

	pSingleGroup := *p1
	pSingleGroup.Groups = []string{"ops"}
	tokSingle, err := srv.mintConsoleCredential(&pSingleGroup)
	require.NoError(t, err)
	require.NotEqual(t, first, tokSingle)
	require.NotEqual(t, tokEmpty, tokSingle)

	// Different verified flag or subject must never collide.
	pUnverified := *p1
	pUnverified.EmailVerified = false
	tokUnverified, err := srv.mintConsoleCredential(&pUnverified)
	require.NoError(t, err)
	require.NotEqual(t, first, tokUnverified)

	// Concurrent reads/writes must be race-free.
	var wg sync.WaitGroup
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 100 {
				tok, mintErr := srv.mintConsoleCredential(p1)
				if mintErr != nil || tok != first {
					t.Errorf("concurrent mint mismatch: err=%v", mintErr)
					return
				}
			}
		}()
	}
	wg.Wait()
}

func BenchmarkMintConsoleCredentialParallel(b *testing.B) {
	srv := &Server{secret: testSecret}
	p := &auth.Principal{
		Subject:       "bench-user",
		Email:         "bench@example.com",
		EmailVerified: true,
		Name:          "Bench User",
		Groups:        []string{"ops", "platform"},
		Agent:         "bench-agent",
	}
	if _, err := srv.mintConsoleCredential(p); err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			tok, err := srv.mintConsoleCredential(p)
			if err != nil || tok == "" {
				b.Fatalf("mintConsoleCredential failed: %v", err)
			}
		}
	})
}
