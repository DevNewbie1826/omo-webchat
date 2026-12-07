package api

import (
	"context"
	"errors"

	"github.com/DevNewbie1826/omo-webchat/internal/engines"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
)

func providerEngineAcquirer(pool *engines.Pool, identities *identity.Store) ProviderEngineAcquire {
	return func(ctx context.Context, userID string) (ProviderLoginEngine, func(), error) {
		engine, release, err := pool.Acquire(ctx, userID)
		if err != nil {
			return ProviderLoginEngine{}, nil, err
		}
		account, ok := identities.Account(userID)
		if !ok {
			release()
			return ProviderLoginEngine{}, nil, errors.New("provider account is unavailable")
		}
		return ProviderLoginEngine{
			Client: engine.Client,
			DialAttach: func(attachCtx context.Context) (ProviderRPCClient, error) {
				return engine.DialAttach(attachCtx)
			},
			Done: engine.Done(),
			Home: account.Home,
		}, release, nil
	}
}
