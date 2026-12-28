package queue

//go:generate mockgen -source queue.go -destination mock.go -package queue

import (
	"context"

	"github.com/gopad/gopad-api/pkg/config"
)

// Broker defines the interface used by the rest of the app, regardless of
// whether the underlying NATS instance is embedded or external. Publish and
// Subscribe are a lightweight notification bus: a message published to a
// subject with no current subscriber is dropped, durability lives in the
// database. Enqueue and Work are the durable job queue for background work
// like cleanups: a job stays until a worker has finished it.
type Broker interface {
	// Publish fires a notification on subject. If nothing is currently
	// subscribed, the message is silently dropped.
	Publish(ctx context.Context, subject string, payload []byte) error

	// Subscribe registers handler to be called for every message published
	// on subject, returning a function to stop receiving them.
	Subscribe(ctx context.Context, subject string, handler func(payload []byte)) (unsubscribe func() error, err error)

	// Enqueue stores a job on the durable queue name, it is worked by exactly
	// one worker and survives a restart. A job whose id was enqueued within
	// the last day is dropped, an empty id never is.
	Enqueue(ctx context.Context, name, id string, payload []byte) error

	// Work calls handler for the jobs of the durable queue name until the
	// returned function stops it. A failing handler gets the job again later.
	Work(ctx context.Context, name string, handler Handler) (stop func() error, err error)

	// DeadLetters lists up to limit dead letters after the cursor, oldest
	// first, a cursor of 0 starts at the beginning. Pass the sequence of the
	// last dead letter to get the next page. The payload is never part of it.
	DeadLetters(ctx context.Context, limit int, cursor uint64) ([]DeadLetter, error)

	// DeadLetterPage returns one page of the dead letters in the order of the
	// stream, newest first or oldest first, reading only the messages of the
	// page.
	DeadLetterPage(ctx context.Context, offset, limit int, newestFirst bool) ([]DeadLetter, error)

	// CountDead returns how many dead letters there are.
	CountDead(ctx context.Context) (int64, error)

	// RetryDead puts the dead letter back on its queue as a new job and
	// removes it, ErrDeadLetterNotFound says it is not there (any more).
	RetryDead(ctx context.Context, seq uint64) error

	// DiscardDead removes a dead letter without retrying it.
	DiscardDead(ctx context.Context, seq uint64) error

	// Ready reports whether the broker is ready to serve requests.
	Ready(ctx context.Context) error

	// Close releases any resources held by the broker.
	Close() error
}

// New builds a Broker for the given config, choosing embedded or external
// mode based on cfg.Driver: nats connects to an
// external NATS server, embedded runs one in the process.
func New(cfg config.Queue, opts ...Option) (Broker, error) {
	switch cfg.Driver {
	case "nats":
		return newExternal(cfg, opts...)
	}

	return newEmbedded(cfg, opts...)
}
