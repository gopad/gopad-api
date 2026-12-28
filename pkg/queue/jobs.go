package queue

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/gopad/gopad-api/pkg/config"
	"github.com/gopad/gopad-api/pkg/tracing"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"go.opentelemetry.io/otel/attribute"
)

const (
	// jobStream is the JetStream stream that holds every job queue.
	jobStream = "JOBS"

	// jobPrefix is the subject prefix of the job queues, the queue "cleanup"
	// lives on jobs.cleanup.
	jobPrefix = "jobs."

	// jobDedupe is how long a job id is remembered after it was enqueued, a
	// job with the same id inside the window is dropped. It has to be longer
	// than the interval of any periodic job, see Enqueue.
	jobDedupe = 24 * time.Hour

	// jobAckWait is how long a worker may take for one job before the job is
	// handed to another worker.
	jobAckWait = 2 * time.Minute

	// jobMaxDeliver is how often a failing job is tried before it goes to the
	// dead letters.
	jobMaxDeliver = 5
)

// jobRetryDelay is the pause before a failed job is tried again.
var jobRetryDelay = 30 * time.Second

// SetRetryDelay changes the pause before a failed job is tried again, tests
// shorten it.
func SetRetryDelay(delay time.Duration) {
	jobRetryDelay = delay
}

// Handler works one job. Returning an error hands the job back to the queue,
// so a handler has to be idempotent.
type Handler func(ctx context.Context, payload []byte) error

// durable is the durable half of a broker, a work queue on a JetStream
// stream plus the stream of the dead letters. The embedded and the external
// broker both build it from their connection.
type durable struct {
	js       jetstream.JetStream
	observer Observer
}

// newDurable makes sure the streams of the job queues and their dead letters
// exist and watches the jobs that used up their deliveries.
func newDurable(ctx context.Context, nc *nats.Conn, storage jetstream.StorageType, cfg config.Queue, opts ...Option) (*durable, error) {
	js, err := jetstream.New(nc)

	if err != nil {
		return nil, fmt.Errorf("failed to open the job queue: %w", err)
	}

	if _, err := js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{
		Name:       jobStream,
		Subjects:   []string{jobPrefix + ">"},
		Retention:  jetstream.WorkQueuePolicy,
		Storage:    storage,
		Duplicates: jobDedupe,
	}); err != nil {
		return nil, fmt.Errorf("failed to create the stream of the job queues: %w", err)
	}

	// The window of duplicates cannot be longer than the stream keeps its
	// messages.
	window := jobDedupe

	if cfg.DLQMaxAge > 0 && cfg.DLQMaxAge < window {
		window = cfg.DLQMaxAge
	}

	if _, err := js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{
		Name:       dlqStream,
		Subjects:   []string{dlqPrefix + ">"},
		Retention:  jetstream.LimitsPolicy,
		Storage:    storage,
		MaxAge:     cfg.DLQMaxAge,
		Duplicates: window,
	}); err != nil {
		return nil, fmt.Errorf("failed to create the stream of the dead letters: %w", err)
	}

	settings := &options{}

	for _, opt := range opts {
		opt(settings)
	}

	d := &durable{js: js, observer: settings.observer}

	if err := d.watchExhausted(nc); err != nil {
		return nil, err
	}

	return d, nil
}

// Enqueue stores a job durably. A job whose id was enqueued before, inside the
// last day, is dropped without an error: that is how several replicas that
// all want the same periodic job end up with one.
func (d *durable) Enqueue(ctx context.Context, name, id string, payload []byte) error {
	msg := &nats.Msg{
		Subject: jobPrefix + name,
		Data:    payload,
		Header:  nats.Header{},
	}

	if id != "" {
		msg.Header.Set(headerMsgID, id)
	}

	carrier := map[string]string{}
	tracing.Inject(ctx, carrier)

	if parent := carrier[tracing.HeaderTraceParent]; parent != "" {
		msg.Header.Set(tracing.HeaderTraceParent, parent)
	}

	if _, err := d.js.PublishMsg(ctx, msg); err != nil {
		return fmt.Errorf("failed to enqueue job %s: %w", name, err)
	}

	return nil
}

// Work runs handler for the jobs of the queue until stop is called. Several
// workers of one queue, in this process or another one, share its jobs.
func (d *durable) Work(ctx context.Context, name string, handler Handler) (func() error, error) {
	consumer, err := d.js.CreateOrUpdateConsumer(ctx, jobStream, jetstream.ConsumerConfig{
		Durable:       name,
		FilterSubject: jobPrefix + name,
		AckPolicy:     jetstream.AckExplicitPolicy,
		AckWait:       jobAckWait,
		MaxDeliver:    jobMaxDeliver,
	})

	if err != nil {
		return nil, fmt.Errorf("failed to create the worker of job %s: %w", name, err)
	}

	cc, err := consumer.Consume(func(msg jetstream.Msg) {
		d.work(name, handler, msg)
	})

	if err != nil {
		return nil, fmt.Errorf("failed to start the worker of job %s: %w", name, err)
	}

	return func() error {
		cc.Stop()

		return nil
	}, nil
}

// work runs one job and settles the message. A job that failed its last
// delivery, or whose handler called the failure permanent, is kept in the
// dead letters before it is terminated, and when that fails the message stays
// so that the job is not lost.
func (d *durable) work(name string, handler Handler, msg jetstream.Msg) {
	ctx, cancel := context.WithTimeout(context.Background(), jobAckWait)
	defer cancel()

	ctx = tracing.Extract(ctx, func(key string) string {
		return msg.Headers().Get(key)
	})

	var (
		attempts uint64
		seq      uint64
	)

	if meta, err := msg.Metadata(); err == nil {
		attempts = meta.NumDelivered
		seq = meta.Sequence.Stream
	}

	ctx, span := tracing.Start(
		ctx,
		"queue.work",
		attribute.String("queue.name", name),
		attribute.Int64("queue.attempt", int64(attempts)),
	)
	defer span.End()

	err := handler(ctx, msg.Data())

	if err == nil {
		_ = msg.Ack()

		return
	}

	tracing.Fail(span, err)

	slog.Error(
		"Failed to work job",
		slog.Any("error", err),
		slog.String("job", name),
		slog.String("trace_id", tracing.TraceID(ctx)),
	)

	last := attempts >= jobMaxDeliver

	if !last && !IsPermanent(err) {
		_ = msg.NakWithDelay(jobRetryDelay)

		return
	}

	reason := ReasonFailed

	if IsPermanent(err) {
		reason = ReasonPermanent
	}

	if derr := d.deadLetter(ctx, name, seq, msg.Data(), nats.Header(msg.Headers()), attempts, reason, shorten(err)); derr != nil {
		tracing.Fail(span, derr)

		slog.Error(
			"Failed to keep job in the dead letters",
			slog.Any("error", derr),
			slog.String("job", name),
		)

		// Not lost: the message is delivered again, and when its deliveries
		// are used up the advisory of the stream dead letters it.
		_ = msg.NakWithDelay(jobRetryDelay)

		return
	}

	slog.Error(
		"Moved job to the dead letters",
		slog.String("job", name),
		slog.Uint64("tries", attempts),
		slog.String("reason", reason),
	)

	_ = msg.Term()
}

// ready reports whether the job queues can be used.
func (d *durable) ready(ctx context.Context) error {
	if _, err := d.js.Stream(ctx, jobStream); err != nil {
		return errors.Join(errors.New("job queue is not available"), err)
	}

	return nil
}
