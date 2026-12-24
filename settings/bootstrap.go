package settings

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func Bootstrap(pool *pgxpool.Pool, envLookup func(string) string) (*Store, error) {
	s := NewStore(pool).WithEnvLookup(envLookup)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, key := range KeyOrder {
		if !seedable(key) {
			// Decision D2: new-generation keys (smtp_*, site_verification_meta)
			// are never seeded — see the comment block in keys.go.
			continue
		}
		_, found, err := s.Get(ctx, key)
		if err != nil {
			return nil, fmt.Errorf("settings bootstrap get %s: %w", key, err)
		}
		if found {
			continue
		}
		init := s.effectiveValue(key, "", false)
		if err := s.Set(ctx, key, init, "bootstrap"); err != nil {
			return nil, fmt.Errorf("settings bootstrap set %s: %w", key, err)
		}
	}
	return s, nil
}
