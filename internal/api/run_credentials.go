package api

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/DevNewbie1826/omo-webchat/internal/accounts"
	"github.com/DevNewbie1826/omo-webchat/internal/credentials"
	"github.com/DevNewbie1826/omo-webchat/internal/identity"
	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

var sharedCredentialProviderIDs = [...]privproto.ProviderID{
	privproto.ProviderAnthropic,
	privproto.ProviderOpenAI,
	privproto.ProviderGoogle,
	privproto.ProviderOpenRouter,
}

type sharedCredentialRuntime struct {
	store  *credentials.Store
	proxy  *credentials.Proxy
	server *http.Server
}

func startSharedCredentialRuntime(stateDir string, identities *identity.Store, logger *slog.Logger) (*sharedCredentialRuntime, error) {
	store, err := credentials.Open(stateDir, identities)
	if err != nil {
		return nil, err
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	proxy, err := credentials.NewProxy(store, "http://"+listener.Addr().String())
	if err != nil {
		_ = listener.Close()
		return nil, err
	}
	server := &http.Server{Handler: proxy, ReadHeaderTimeout: 10 * time.Second}
	runtime := &sharedCredentialRuntime{store: store, proxy: proxy, server: server}
	go func() {
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("shared credential proxy stopped", "err", err)
		}
	}()
	return runtime, nil
}

func (runtime *sharedCredentialRuntime) Close(ctx context.Context) error {
	if err := runtime.server.Shutdown(ctx); err != nil {
		return errors.Join(err, runtime.server.Close())
	}
	return nil
}

func sharedProviderResolver(proxy *credentials.Proxy, logger *slog.Logger) accounts.SharedProviderResolver {
	return func(userID string) []accounts.SharedProvider {
		providers := make([]accounts.SharedProvider, 0, len(sharedCredentialProviderIDs))
		for _, provider := range sharedCredentialProviderIDs {
			id := credentials.ProviderID(provider)
			baseURL, err := proxy.ManagedBaseURL(userID, id)
			if err != nil {
				if !errors.Is(err, credentials.ErrNotFound) &&
					!errors.Is(err, credentials.ErrForbidden) &&
					!errors.Is(err, credentials.ErrUnauthorized) {
					logger.Error("resolving shared provider endpoint", "provider", provider, "err", err)
				}
				continue
			}
			providers = append(providers, accounts.SharedProvider{ID: string(provider), BaseURL: baseURL})
		}
		return providers
	}
}

func providerKeyPlaceholders(store *credentials.Store, logger *slog.Logger) func(identity.Account) []privproto.ProviderKeyPlaceholder {
	if store == nil {
		return nil
	}
	return func(account identity.Account) []privproto.ProviderKeyPlaceholder {
		placeholders := make([]privproto.ProviderKeyPlaceholder, 0, len(sharedCredentialProviderIDs))
		for _, provider := range sharedCredentialProviderIDs {
			id := credentials.ProviderID(provider)
			if err := store.RevokePlaceholder(account.UserID, id); err != nil {
				logger.Error("revoking shared provider placeholder", "user_id", account.UserID, "provider", provider, "err", err)
				continue
			}
			token, err := store.IssuePlaceholder(account.UserID, id)
			if errors.Is(err, credentials.ErrNotFound) ||
				errors.Is(err, credentials.ErrForbidden) ||
				errors.Is(err, credentials.ErrUnauthorized) {
				continue
			}
			if err != nil {
				logger.Error("issuing shared provider placeholder", "user_id", account.UserID, "provider", provider, "err", err)
				continue
			}
			placeholders = append(placeholders, privproto.ProviderKeyPlaceholder{
				Provider: provider, Value: token.Value(),
			})
		}
		return placeholders
	}
}
