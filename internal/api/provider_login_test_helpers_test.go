package api

import (
	"context"
)

func newTestProviderLoginManager(
	acquire ProviderEngineAcquire,
	broadcast ProviderFrameBroadcast,
	recompose ProviderCredentialsChanged,
) *ProviderLoginManager {
	return NewProviderLoginManager(context.Background(), ProviderLoginManagerConfig{
		Acquire: acquire, Broadcast: broadcast, Recompose: recompose,
	})
}
