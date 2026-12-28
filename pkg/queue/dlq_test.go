package queue

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gopad/gopad-api/pkg/config"
	"github.com/gopad/gopad-api/pkg/tracing"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

type counting struct {
	queues chan string
}

func (c counting) DeadLettered(queue string) { c.queues <- queue }

func memoryBroker(t *testing.T, opts ...Option) Broker {
	t.Helper()

	SetRetryDelay(10 * time.Millisecond)
	t.Cleanup(func() { SetRetryDelay(30 * time.Second) })

	broker, err := New(config.Queue{
		Driver:    config.QueueDriverEmbedded,
		Embedded:  config.QueueEmbedded{Store: config.QueueStoreMemory},
		DLQMaxAge: time.Hour,
	}, opts...)

	require.NoError(t, err)
	t.Cleanup(func() { _ = broker.Close() })

	return broker
}

func waitDead(t *testing.T, broker Broker, want int64) {
	t.Helper()

	require.Eventually(t, func() bool {
		count, err := broker.CountDead(context.Background())

		return err == nil && count == want
	}, 10*time.Second, 20*time.Millisecond)
}

func TestJobThatExhaustsItsDeliveriesIsDeadLettered(t *testing.T) {
	observer := counting{queues: make(chan string, 4)}
	broker := memoryBroker(t, WithObserver(observer))
	ctx := context.Background()

	var (
		tries atomic.Int32
		fixed atomic.Bool
		done  = make(chan string, 1)
	)

	stop, err := broker.Work(ctx, "flaky", func(_ context.Context, payload []byte) error {
		tries.Add(1)

		if !fixed.Load() {
			return errors.New("boom with token=hunter2 inside\nsecond line")
		}

		done <- string(payload)

		return nil
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = stop() })

	require.NoError(t, broker.Enqueue(ctx, "flaky", "job-1", []byte("secret payload")))
	waitDead(t, broker, 1)

	require.EqualValues(t, jobMaxDeliver, tries.Load())
	require.Equal(t, "flaky", <-observer.queues)

	letters, err := broker.DeadLetters(ctx, 10, 0)
	require.NoError(t, err)
	require.Len(t, letters, 1)

	letter := letters[0]
	require.Equal(t, "flaky", letter.Queue)
	require.Equal(t, jobMaxDeliver, letter.Attempts)
	require.Equal(t, ReasonFailed, letter.Reason)
	require.Equal(t, "job-1", letter.MessageID)
	require.Equal(t, len("secret payload"), letter.Size)
	require.False(t, letter.FailedAt.IsZero())
	require.Contains(t, letter.Error, "boom")
	require.NotContains(t, letter.Error, "hunter2")
	require.NotContains(t, letter.Error, "\n")

	// The cursor continues behind the last one.
	rest, err := broker.DeadLetters(ctx, 10, letter.Sequence)
	require.NoError(t, err)
	require.Empty(t, rest)

	// Fixed and retried: the job runs again with its payload, and the dead
	// letter is gone.
	fixed.Store(true)
	require.NoError(t, broker.RetryDead(ctx, letter.Sequence))

	select {
	case payload := <-done:
		require.Equal(t, "secret payload", payload)
	case <-time.After(10 * time.Second):
		t.Fatal("retried job was not worked")
	}

	waitDead(t, broker, 0)

	// A second retry of the same dead letter finds nothing.
	require.ErrorIs(t, broker.RetryDead(ctx, letter.Sequence), ErrDeadLetterNotFound)
}

func TestPermanentErrorIsDeadLetteredAtOnce(t *testing.T) {
	broker := memoryBroker(t)
	ctx := context.Background()

	var tries atomic.Int32

	stop, err := broker.Work(ctx, "broken", func(context.Context, []byte) error {
		tries.Add(1)

		return Permanent(errors.New("payload does not parse"))
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = stop() })

	require.NoError(t, broker.Enqueue(ctx, "broken", "", []byte("x")))
	waitDead(t, broker, 1)

	require.EqualValues(t, 1, tries.Load())

	letters, err := broker.DeadLetters(ctx, 10, 0)
	require.NoError(t, err)
	require.Equal(t, ReasonPermanent, letters[0].Reason)
	require.Equal(t, 1, letters[0].Attempts)
	require.True(t, IsPermanent(Permanent(errors.New("x"))))
	require.False(t, IsPermanent(errors.New("x")))
	require.NoError(t, Permanent(nil))
}

func TestDiscardDeadIsIdempotent(t *testing.T) {
	broker := memoryBroker(t)
	ctx := context.Background()

	stop, err := broker.Work(ctx, "gone", func(context.Context, []byte) error {
		return Permanent(errors.New("nope"))
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = stop() })

	require.NoError(t, broker.Enqueue(ctx, "gone", "", []byte("x")))
	waitDead(t, broker, 1)

	letters, err := broker.DeadLetters(ctx, 0, 0)
	require.NoError(t, err)

	require.NoError(t, broker.DiscardDead(ctx, letters[0].Sequence))
	require.ErrorIs(t, broker.DiscardDead(ctx, letters[0].Sequence), ErrDeadLetterNotFound)
	require.ErrorIs(t, broker.DiscardDead(ctx, 0), ErrDeadLetterNotFound)
	require.ErrorIs(t, broker.RetryDead(ctx, 9999), ErrDeadLetterNotFound)
	waitDead(t, broker, 0)
}

// A worker that dies on its last delivery never answers, the advisory of the
// stream is what puts the job into the dead letters.
func TestAdvisoryDeadLettersExhaustedJob(t *testing.T) {
	observer := counting{queues: make(chan string, 4)}
	broker := memoryBroker(t, WithObserver(observer))
	ctx := context.Background()

	d := broker.(*embedded).durable

	consumer, err := d.js.CreateOrUpdateConsumer(ctx, jobStream, jetstream.ConsumerConfig{
		Durable:       "crash",
		FilterSubject: jobPrefix + "crash",
		AckPolicy:     jetstream.AckExplicitPolicy,
		AckWait:       200 * time.Millisecond,
		MaxDeliver:    2,
	})
	require.NoError(t, err)

	// The worker takes the message and dies without an answer, twice.
	cc, err := consumer.Consume(func(jetstream.Msg) {})
	require.NoError(t, err)
	t.Cleanup(cc.Stop)

	require.NoError(t, broker.Enqueue(ctx, "crash", "crash-1", []byte("payload")))
	waitDead(t, broker, 1)

	letters, err := broker.DeadLetters(ctx, 10, 0)
	require.NoError(t, err)
	require.Equal(t, "crash", letters[0].Queue)
	require.Equal(t, ReasonExhausted, letters[0].Reason)
	require.Equal(t, 2, letters[0].Attempts)
	require.Equal(t, "crash-1", letters[0].MessageID)
	require.Equal(t, "crash", <-observer.queues)

	// The job is removed from the job stream, a retry brings it back.
	info, err := consumer.Info(ctx)
	require.NoError(t, err)
	require.Zero(t, info.NumPending+uint64(info.NumAckPending))
}

func TestDeadLetterWithoutQueueHeaderUsesItsSubject(t *testing.T) {
	broker := memoryBroker(t)
	ctx := context.Background()
	d := broker.(*embedded).durable

	_, err := d.js.Publish(ctx, dlqPrefix+"x", []byte("x"))
	require.NoError(t, err)

	letters, err := broker.DeadLetters(ctx, 10, 0)
	require.NoError(t, err)
	require.Len(t, letters, 1)
	require.Equal(t, "x", letters[0].Queue)

	require.NoError(t, broker.DiscardDead(ctx, letters[0].Sequence))

	require.False(t, validQueue("a.b"))
	require.False(t, validQueue(""))
	require.True(t, validQueue("cleanup"))
}

func TestWorkTracesAndKeepsTheTraceOfTheDeadLetter(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	previous := otel.GetTracerProvider()

	otel.SetTracerProvider(provider)
	t.Cleanup(func() { otel.SetTracerProvider(previous) })

	broker := memoryBroker(t)
	ctx, parent := tracing.Start(context.Background(), "request")

	stop, err := broker.Work(ctx, "traced", func(context.Context, []byte) error {
		return Permanent(errors.New("nope"))
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = stop() })

	require.NoError(t, broker.Enqueue(ctx, "traced", "", nil))
	waitDead(t, broker, 1)
	parent.End()

	letters, err := broker.DeadLetters(ctx, 10, 0)
	require.NoError(t, err)
	require.Equal(t, tracing.TraceID(ctx), letters[0].TraceID)

	var found bool

	for _, span := range recorder.Ended() {
		if span.Name() != "queue.work" {
			continue
		}

		found = true

		require.Equal(t, parent.SpanContext().TraceID(), span.SpanContext().TraceID())
		require.Equal(t, "Error", span.Status().Code.String())

		attrs := map[string]string{}

		for _, attr := range span.Attributes() {
			attrs[string(attr.Key)] = attr.Value.String()
		}

		require.Equal(t, "traced", attrs["queue.name"])
		require.Equal(t, "1", attrs["queue.attempt"])
	}

	require.True(t, found, "no queue.work span was recorded")
}

func TestCollectorExposesDeadLetters(t *testing.T) {
	collector := NewCollector("app")
	broker := memoryBroker(t, WithObserver(collector))
	collector.Watch(broker)

	registry := prometheus.NewRegistry()
	registry.MustRegister(collector)

	ctx := context.Background()

	stop, err := broker.Work(ctx, "metered", func(context.Context, []byte) error {
		return Permanent(errors.New("nope"))
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = stop() })

	require.NoError(t, broker.Enqueue(ctx, "metered", "", nil))
	waitDead(t, broker, 1)

	require.NoError(t, testutil.GatherAndCompare(registry, strings.NewReader(`
# HELP app_job_dead_letters Number of jobs that wait in the dead letters.
# TYPE app_job_dead_letters gauge
app_job_dead_letters 1
# HELP app_job_dead_letters_total Total number of jobs that were dead lettered by this process, by queue.
# TYPE app_job_dead_letters_total counter
app_job_dead_letters_total{queue="metered"} 1
`)))
}

func seqs(letters []DeadLetter) []uint64 {
	out := make([]uint64, len(letters))

	for i, letter := range letters {
		out[i] = letter.Sequence
	}

	return out
}

func TestDeadLetterPageWalksTheStream(t *testing.T) {
	broker := memoryBroker(t)
	ctx := context.Background()
	d := broker.(*embedded).durable

	for i := range 9 {
		_, err := d.js.Publish(ctx, dlqPrefix+fmt.Sprintf("q%d", i%3), []byte(strings.Repeat("x", i+1)))
		require.NoError(t, err)
	}

	// Gaps in the sequences: 2, 3 and 8 are gone.
	for _, seq := range []uint64{2, 3, 8} {
		require.NoError(t, broker.DiscardDead(ctx, seq))
	}

	oldest, err := broker.DeadLetterPage(ctx, 0, 100, false)
	require.NoError(t, err)
	require.Equal(t, []uint64{1, 4, 5, 6, 7, 9}, seqs(oldest))

	newest, err := broker.DeadLetterPage(ctx, 0, 100, true)
	require.NoError(t, err)
	require.Equal(t, []uint64{9, 7, 6, 5, 4, 1}, seqs(newest))

	page, err := broker.DeadLetterPage(ctx, 2, 2, false)
	require.NoError(t, err)
	require.Equal(t, []uint64{5, 6}, seqs(page))

	page, err = broker.DeadLetterPage(ctx, 4, 3, true)
	require.NoError(t, err)
	require.Equal(t, []uint64{4, 1}, seqs(page))

	page, err = broker.DeadLetterPage(ctx, 6, 3, false)
	require.NoError(t, err)
	require.Empty(t, page)

	// The same through DeadPage, which sorts by the stream for time columns.
	got, total, err := DeadPage(ctx, broker, "failed_at", true, 1, 2)
	require.NoError(t, err)
	require.EqualValues(t, 6, total)
	require.Equal(t, []uint64{7, 6}, seqs(got))

	// Another column sorts in memory, here by size, the largest first.
	got, _, err = DeadPage(ctx, broker, "size", true, 0, 2)
	require.NoError(t, err)
	require.Equal(t, []uint64{9, 7}, seqs(got))

	_, _, err = DeadPage(ctx, broker, "payload", false, 0, 2)
	require.Error(t, err)
}

func TestDeadLetterPageOfAnEmptyStream(t *testing.T) {
	broker := memoryBroker(t)

	page, err := broker.DeadLetterPage(context.Background(), 0, 10, true)
	require.NoError(t, err)
	require.Empty(t, page)
}
