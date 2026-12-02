package omorpc

import (
	"context"
	"net"
	"time"
)

// Config tunes the client. Zero-valued fields are replaced field-wise by
// DefaultConfig values, so partial configs keep sane defaults.
type Config struct {
	EventBuffer          int
	MaxLineBytes         int
	WriteTimeout         time.Duration
	ReconnectInitial     time.Duration
	ReconnectMax         time.Duration
	ReconnectMaxAttempts int
	Dial                 func(ctx context.Context) (net.Conn, error)
	// AuthKey loads the key record for one RPC launch; found=false permits the
	// protocol's compatibility path when the host has no matching record.
	AuthKey func(ctx context.Context, launchID string) ([]byte, bool, error)

	// OnDialNotExist, when non-nil, runs at most once per reconnect flight
	// after a dial attempt failed because the socket path does not exist.
	// It gives the embedder one chance to restore the endpoint (for example
	// by re-running daemon startup) before the next retry. Hook errors and
	// panics never influence the retry loop; a nil hook keeps the plain
	// retry behavior.
	OnDialNotExist func(ctx context.Context) error

	// OnEpochChange, when non-nil, is invoked after each connection-epoch
	// transition: (prev, zero) when the current epoch died, and (prev, next)
	// when a newly dialed epoch became current. prev is the epoch that was
	// current before the transition, zero when there was none. The callback
	// runs on the goroutine that observed the transition, must not block,
	// and must not call back into the client. It gives embedders a
	// transport-loss signal that does not depend on issuing a request.
	OnEpochChange func(prev, next EpochToken)

	// NoReconnect disables re-dial after the live transport dies. That
	// epoch ends — its event stream closes and EpochCurrent reports
	// false — and later calls fail with ErrDisconnected. The zero value
	// keeps the default reconnect budget (250ms initial, 5s max, 8
	// attempts).
	NoReconnect bool
}

// DefaultConfig is the zero-argument configuration.
func DefaultConfig() Config {
	return Config{
		EventBuffer:          64,
		MaxLineBytes:         defaultMaxLineBytes,
		WriteTimeout:         5 * time.Second,
		ReconnectInitial:     250 * time.Millisecond,
		ReconnectMax:         5 * time.Second,
		ReconnectMaxAttempts: 8,
	}
}

func normalizeConfig(cfg Config) Config {
	defaults := DefaultConfig()
	if cfg.EventBuffer == 0 {
		cfg.EventBuffer = defaults.EventBuffer
	}
	if cfg.MaxLineBytes == 0 {
		cfg.MaxLineBytes = defaults.MaxLineBytes
	}
	if cfg.WriteTimeout == 0 {
		cfg.WriteTimeout = defaults.WriteTimeout
	}
	if cfg.ReconnectInitial == 0 {
		cfg.ReconnectInitial = defaults.ReconnectInitial
	}
	if cfg.ReconnectMax == 0 {
		cfg.ReconnectMax = defaults.ReconnectMax
	}
	if cfg.ReconnectMaxAttempts == 0 {
		cfg.ReconnectMaxAttempts = defaults.ReconnectMaxAttempts
	}
	if cfg.EventBuffer < 1 {
		cfg.EventBuffer = defaults.EventBuffer
	}
	if cfg.MaxLineBytes < 1 {
		cfg.MaxLineBytes = defaults.MaxLineBytes
	}
	if cfg.WriteTimeout < 0 {
		cfg.WriteTimeout = defaults.WriteTimeout
	}
	if cfg.ReconnectInitial < 0 {
		cfg.ReconnectInitial = defaults.ReconnectInitial
	}
	if cfg.ReconnectMax < cfg.ReconnectInitial {
		cfg.ReconnectMax = cfg.ReconnectInitial
	}
	if cfg.ReconnectMaxAttempts < 1 {
		cfg.ReconnectMaxAttempts = 1
	}
	return cfg
}
