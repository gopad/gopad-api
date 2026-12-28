package queue

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"log/slog"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gopad/gopad-api/pkg/tracing"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/prometheus/client_golang/prometheus"
)

const (
	// dlqStream is the JetStream stream that keeps the jobs that gave up.
	dlqStream = "JOBS_DLQ"

	// dlqPrefix is the subject prefix of the dead letters, the dead letters of
	// the queue "cleanup" live on dlq.cleanup.
	dlqPrefix = "dlq."

	// advisoryMaxDeliveries is the subject of the advisories JetStream sends
	// when a message of the job stream used up its deliveries, whatever the
	// worker did with it.
	advisoryMaxDeliveries = "$JS.EVENT.ADVISORY.CONSUMER.MAX_DELIVERIES." + jobStream + ".*"

	// MaxDeadLetterPage is the most dead letters one call returns.
	MaxDeadLetterPage = 500

	// maxErrorLength cuts the error that is kept with a dead letter.
	maxErrorLength = 512

	// ReasonExhausted is the reason of a job that used up its deliveries
	// without a result, because its worker died.
	ReasonExhausted = "exhausted its delivery attempts without a result"

	// ReasonPermanent is the reason of a job whose handler said that trying
	// again does not help.
	ReasonPermanent = "failed permanently"

	// ReasonFailed is the reason of a job whose last delivery failed.
	ReasonFailed = "failed its last delivery attempt"

	headerQueue    = "Job-Queue"
	headerError    = "Job-Error"
	headerAttempts = "Job-Attempts"
	headerFailedAt = "Job-Failed-At"
	headerReason   = "Job-Reason"
	headerJobID    = "Job-Id"
	headerMsgID    = "Nats-Msg-Id"
)

var (
	// ErrDeadLetterNotFound is returned for a sequence that is not, or no
	// longer, in the dead letter stream.
	ErrDeadLetterNotFound = errors.New("dead letter not found")

	// ErrDeadLetterUnreadable is returned when a dead letter names no queue it
	// could go back to, it can only be discarded.
	ErrDeadLetterUnreadable = errors.New("the dead letter names no queue")

	// secretPattern matches what must never be kept in a dead letter: access
	// tokens and values that follow a credential like key.
	secretPattern = regexp.MustCompile(`(?i)(gpt_[a-z0-9_]+|(?:token|password|secret|authorization|bearer)["']?\s*[=:]?\s*\S+)`)
)

// permanent marks an error that no further delivery can fix.
type permanent struct {
	err error
}

func (p permanent) Error() string { return p.err.Error() }
func (p permanent) Unwrap() error { return p.err }

// Permanent wraps the error of a handler that retrying cannot fix, a payload
// that does not parse for example: the job goes to the dead letters at once
// and not after all its deliveries.
func Permanent(err error) error {
	if err == nil {
		return nil
	}

	return permanent{err: err}
}

// IsPermanent reports whether the error was marked with Permanent.
func IsPermanent(err error) bool {
	var p permanent

	return errors.As(err, &p)
}

// DeadLetter describes a job that gave up. It never carries the payload of
// the job, which can hold data of a user.
type DeadLetter struct {
	// Sequence identifies the dead letter in its stream.
	Sequence uint64 `json:"sequence"`

	// Queue is the name of the queue the job came from.
	Queue string `json:"queue"`

	// Error is the last error of the job, shortened and without credentials.
	Error string `json:"error"`

	// Reason says why the job was dead lettered.
	Reason string `json:"reason"`

	// Attempts is how often the job was delivered.
	Attempts int `json:"attempts"`

	// FailedAt is when the job was dead lettered.
	FailedAt time.Time `json:"failed_at"`

	// TraceID is the trace the job was enqueued in, empty without one.
	TraceID string `json:"trace_id"`

	// MessageID is the id the job was enqueued with, empty without one.
	MessageID string `json:"message_id"`

	// Size is the size of the payload in bytes.
	Size int `json:"size"`
}

// Observer is told about what the queue does that an operator wants to count.
type Observer interface {
	// DeadLettered is called once for every job that was dead lettered.
	DeadLettered(queue string)
}

// Option changes how a Broker is built.
type Option func(*options)

type options struct {
	observer Observer
}

// WithObserver reports the events of the queue to the observer.
func WithObserver(observer Observer) Option {
	return func(o *options) {
		o.observer = observer
	}
}

// Collector exposes the dead letters to Prometheus: the gauge
// <namespace>_job_dead_letters is read from the stream at every scrape and the
// counter <namespace>_job_dead_letters_total counts the jobs this process
// dead lettered, by queue.
type Collector struct {
	total *prometheus.CounterVec
	gauge *prometheus.Desc

	mu     sync.RWMutex
	broker Broker
}

// NewCollector returns the collector, hand it to WithObserver and Watch.
func NewCollector(namespace string) *Collector {
	return &Collector{
		total: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "job_dead_letters_total",
			Help:      "Total number of jobs that were dead lettered by this process, by queue.",
		}, []string{"queue"}),
		gauge: prometheus.NewDesc(
			prometheus.BuildFQName(namespace, "", "job_dead_letters"),
			"Number of jobs that wait in the dead letters.",
			nil,
			nil,
		),
	}
}

// Watch tells the collector which broker to count the dead letters of.
func (c *Collector) Watch(broker Broker) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.broker = broker
}

// DeadLettered implements Observer.
func (c *Collector) DeadLettered(queue string) {
	c.total.WithLabelValues(queue).Inc()
}

// Describe implements prometheus.Collector.
func (c *Collector) Describe(ch chan<- *prometheus.Desc) {
	c.total.Describe(ch)
	ch <- c.gauge
}

// Collect implements prometheus.Collector.
func (c *Collector) Collect(ch chan<- prometheus.Metric) {
	c.total.Collect(ch)

	c.mu.RLock()
	broker := c.broker
	c.mu.RUnlock()

	if broker == nil {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	count, err := broker.CountDead(ctx)

	if err != nil {
		slog.Error(
			"Failed to count the dead letters",
			slog.Any("error", err),
		)

		return
	}

	ch <- prometheus.MustNewConstMetric(c.gauge, prometheus.GaugeValue, float64(count))
}

// shorten removes what must not be kept from an error and cuts it.
func shorten(err error) string {
	text := strings.Join(strings.Fields(err.Error()), " ")
	text = secretPattern.ReplaceAllString(text, "[redacted]")

	if len(text) > maxErrorLength {
		text = text[:maxErrorLength] + "..."
	}

	return text
}

// validQueue reports whether a name can be a subject token.
func validQueue(name string) bool {
	return name != "" && !strings.ContainsAny(name, ". *>\t\r\n")
}

// deadLetter keeps a job that gave up, with the facts an operator needs and
// the payload as it was enqueued. The message id makes it idempotent: the
// worker and the advisory of the stream may both report the same job.
func (d *durable) deadLetter(ctx context.Context, name string, seq uint64, data []byte, header nats.Header, attempts uint64, reason string, cause string) error {
	msg := &nats.Msg{
		Subject: dlqPrefix + name,
		Data:    data,
		Header:  nats.Header{},
	}

	msg.Header.Set(headerQueue, name)
	msg.Header.Set(headerError, cause)
	msg.Header.Set(headerReason, reason)
	msg.Header.Set(headerAttempts, strconv.FormatUint(attempts, 10))
	msg.Header.Set(headerFailedAt, time.Now().UTC().Format(time.RFC3339Nano))
	msg.Header.Set(headerMsgID, fmt.Sprintf("dlq-%s-%d", name, seq))

	if id := header.Get(headerMsgID); id != "" {
		msg.Header.Set(headerJobID, id)
	}

	if parent := header.Get(tracing.HeaderTraceParent); parent != "" {
		msg.Header.Set(tracing.HeaderTraceParent, parent)
	} else {
		carrier := map[string]string{}
		tracing.Inject(ctx, carrier)

		if parent := carrier[tracing.HeaderTraceParent]; parent != "" {
			msg.Header.Set(tracing.HeaderTraceParent, parent)
		}
	}

	ack, err := d.js.PublishMsg(ctx, msg)

	if err != nil {
		return fmt.Errorf("failed to dead letter job %s: %w", name, err)
	}

	// A repeated report of the same job is dropped by the stream and must not
	// be counted twice.
	if !ack.Duplicate && d.observer != nil {
		d.observer.DeadLettered(name)
	}

	return nil
}

// watchExhausted dead letters the jobs whose worker never gave an answer: a
// handler that crashed the process on its last delivery leaves the message
// unacknowledged, and JetStream only sends an advisory about it.
func (d *durable) watchExhausted(nc *nats.Conn) error {
	_, err := nc.Subscribe(advisoryMaxDeliveries, func(msg *nats.Msg) {
		var advisory struct {
			Stream     string `json:"stream"`
			Consumer   string `json:"consumer"`
			StreamSeq  uint64 `json:"stream_seq"`
			Deliveries uint64 `json:"deliveries"`
		}

		if err := json.Unmarshal(msg.Data, &advisory); err != nil || advisory.Stream != jobStream {
			return
		}

		d.exhausted(advisory.Consumer, advisory.StreamSeq, advisory.Deliveries)
	})

	if err != nil {
		return fmt.Errorf("failed to watch the exhausted jobs: %w", err)
	}

	return nil
}

// exhausted moves a job that used up its deliveries to the dead letters and
// removes it from the job stream.
func (d *durable) exhausted(name string, seq, attempts uint64) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	ctx, span := tracing.Start(ctx, "queue.dead_letter")
	defer span.End()

	stream, err := d.js.Stream(ctx, jobStream)

	if err != nil {
		tracing.Fail(span, err)

		return
	}

	raw, err := stream.GetMsg(ctx, seq)

	if err != nil {
		// Gone already: another replica handled the same advisory.
		if !errors.Is(err, jetstream.ErrMsgNotFound) {
			tracing.Fail(span, err)

			slog.Error(
				"Failed to read exhausted job",
				slog.Any("error", err),
				slog.String("job", name),
			)
		}

		return
	}

	if err := d.deadLetter(ctx, name, seq, raw.Data, nats.Header(raw.Header), attempts, ReasonExhausted, ReasonExhausted); err != nil {
		tracing.Fail(span, err)

		slog.Error(
			"Failed to dead letter exhausted job",
			slog.Any("error", err),
			slog.String("job", name),
		)

		return
	}

	if err := stream.DeleteMsg(ctx, seq); err != nil && !errors.Is(err, jetstream.ErrMsgNotFound) {
		slog.Error(
			"Failed to remove exhausted job",
			slog.Any("error", err),
			slog.String("job", name),
		)
	}
}

// parseDead reads a dead letter from a raw stream message.
func parseDead(seq uint64, subject string, data []byte, header nats.Header) DeadLetter {
	letter := DeadLetter{
		Sequence:  seq,
		Queue:     header.Get(headerQueue),
		Error:     header.Get(headerError),
		Reason:    header.Get(headerReason),
		MessageID: header.Get(headerJobID),
		Size:      len(data),
	}

	if letter.Queue == "" {
		letter.Queue = strings.TrimPrefix(subject, dlqPrefix)
	}

	letter.Attempts, _ = strconv.Atoi(header.Get(headerAttempts))

	if at, err := time.Parse(time.RFC3339Nano, header.Get(headerFailedAt)); err == nil {
		letter.FailedAt = at
	}

	// traceparent is version-traceid-spanid-flags.
	if parts := strings.Split(header.Get(tracing.HeaderTraceParent), "-"); len(parts) == 4 {
		letter.TraceID = parts[1]
	}

	return letter
}

// DeadLetters returns up to limit dead letters after the cursor, oldest
// first, a cursor of 0 starts at the beginning. Pass the sequence of the last
// dead letter as the next cursor.
func (d *durable) DeadLetters(ctx context.Context, limit int, cursor uint64) ([]DeadLetter, error) {
	if limit <= 0 || limit > MaxDeadLetterPage {
		limit = MaxDeadLetterPage
	}

	consumer, err := d.js.OrderedConsumer(ctx, dlqStream, jetstream.OrderedConsumerConfig{
		DeliverPolicy: jetstream.DeliverByStartSequencePolicy,
		OptStartSeq:   cursor + 1,
	})

	if err != nil {
		return nil, fmt.Errorf("failed to read the dead letters: %w", err)
	}

	letters := make([]DeadLetter, 0, limit)

	// The start sequence of a consumer that begins past the last message
	// delivers nothing, an empty answer is the end of the list.
	batch, err := consumer.FetchNoWait(limit)

	if err != nil {
		return nil, fmt.Errorf("failed to read the dead letters: %w", err)
	}

	for msg := range batch.Messages() {
		meta, err := msg.Metadata()

		if err != nil {
			continue
		}

		letters = append(letters, parseDead(meta.Sequence.Stream, msg.Subject(), msg.Data(), nats.Header(msg.Headers())))
	}

	if err := batch.Error(); err != nil && !errors.Is(err, nats.ErrTimeout) && !errors.Is(err, jetstream.ErrNoMessages) {
		return nil, fmt.Errorf("failed to read the dead letters: %w", err)
	}

	return letters, nil
}

// CountDead returns how many dead letters there are, read from the size of
// the stream.
func (d *durable) CountDead(ctx context.Context) (int64, error) {
	stream, err := d.js.Stream(ctx, dlqStream)

	if err != nil {
		return 0, fmt.Errorf("failed to read the dead letters: %w", err)
	}

	info, err := stream.Info(ctx)

	if err != nil {
		return 0, fmt.Errorf("failed to read the dead letters: %w", err)
	}

	return int64(info.State.Msgs), nil
}

// DeadLetterPage returns one page of the dead letters in the order of the
// stream, newest first or oldest first. The sequences of the page are worked
// out from the state of the stream (first and last sequence and the deleted
// ones) without reading a single message, so only the messages of the page
// are fetched and the cost does not follow the offset.
func (d *durable) DeadLetterPage(ctx context.Context, offset, limit int, newestFirst bool) ([]DeadLetter, error) {
	if limit <= 0 || limit > MaxDeadLetterPage {
		limit = MaxDeadLetterPage
	}

	offset = max(offset, 0)

	stream, err := d.js.Stream(ctx, dlqStream)

	if err != nil {
		return nil, fmt.Errorf("failed to read the dead letters: %w", err)
	}

	info, err := stream.Info(ctx, jetstream.WithDeletedDetails(true))

	if err != nil {
		return nil, fmt.Errorf("failed to read the dead letters: %w", err)
	}

	letters := make([]DeadLetter, 0, limit)

	if info.State.Msgs == 0 {
		return letters, nil
	}

	deleted := make(map[uint64]struct{}, len(info.State.Deleted))

	for _, seq := range info.State.Deleted {
		deleted[seq] = struct{}{}
	}

	skip := offset

	for seq := range sequences(info.State.FirstSeq, info.State.LastSeq, newestFirst) {
		if _, gone := deleted[seq]; gone {
			continue
		}

		if skip > 0 {
			skip--

			continue
		}

		raw, err := stream.GetMsg(ctx, seq)

		if err != nil {
			// Removed since the state was read.
			if errors.Is(err, jetstream.ErrMsgNotFound) {
				continue
			}

			return nil, fmt.Errorf("failed to read the dead letter: %w", err)
		}

		letters = append(letters, parseDead(raw.Sequence, raw.Subject, raw.Data, nats.Header(raw.Header)))

		if len(letters) == limit {
			break
		}
	}

	return letters, nil
}

// sequences yields the numbers from first to last, or from last down to first,
// lazily enough for a loop that stops early.
func sequences(first, last uint64, newestFirst bool) iter.Seq[uint64] {
	return func(yield func(uint64) bool) {
		if newestFirst {
			for seq := last; seq >= first && seq > 0; seq-- {
				if !yield(seq) {
					return
				}
			}

			return
		}

		for seq := first; seq <= last; seq++ {
			if !yield(seq) {
				return
			}
		}
	}
}

// deadMessage finds one dead letter by its sequence.
func (d *durable) deadMessage(ctx context.Context, seq uint64) (jetstream.Stream, *jetstream.RawStreamMsg, error) {
	stream, err := d.js.Stream(ctx, dlqStream)

	if err != nil {
		return nil, nil, fmt.Errorf("failed to read the dead letters: %w", err)
	}

	if seq == 0 {
		return stream, nil, ErrDeadLetterNotFound
	}

	raw, err := stream.GetMsg(ctx, seq)

	if err != nil {
		if errors.Is(err, jetstream.ErrMsgNotFound) {
			return stream, nil, ErrDeadLetterNotFound
		}

		return stream, nil, fmt.Errorf("failed to read the dead letter: %w", err)
	}

	return stream, raw, nil
}

// RetryDead puts a dead letter back on its queue as a new job and removes it
// from the dead letters. It is at least once: when the removal fails the job
// exists twice, which an idempotent handler survives, and a repeated retry of
// the same dead letter is dropped by the job id.
func (d *durable) RetryDead(ctx context.Context, seq uint64) error {
	ctx, span := tracing.Start(ctx, "queue.retry_dead")
	defer span.End()

	stream, raw, err := d.deadMessage(ctx, seq)

	if err != nil {
		tracing.Fail(span, err)

		return err
	}

	letter := parseDead(raw.Sequence, raw.Subject, raw.Data, nats.Header(raw.Header))

	if !validQueue(letter.Queue) {
		return ErrDeadLetterUnreadable
	}

	msg := &nats.Msg{
		Subject: jobPrefix + letter.Queue,
		Data:    raw.Data,
		Header:  nats.Header{},
	}

	msg.Header.Set(headerMsgID, fmt.Sprintf("retry-%d", seq))

	if parent := nats.Header(raw.Header).Get(tracing.HeaderTraceParent); parent != "" {
		msg.Header.Set(tracing.HeaderTraceParent, parent)
	}

	if _, err := d.js.PublishMsg(ctx, msg); err != nil {
		tracing.Fail(span, err)

		return fmt.Errorf("failed to retry dead letter: %w", err)
	}

	if err := stream.DeleteMsg(ctx, seq); err != nil && !errors.Is(err, jetstream.ErrMsgNotFound) {
		tracing.Fail(span, err)

		return fmt.Errorf("failed to remove retried dead letter: %w", err)
	}

	return nil
}

// DiscardDead removes a dead letter without retrying it.
func (d *durable) DiscardDead(ctx context.Context, seq uint64) error {
	ctx, span := tracing.Start(ctx, "queue.discard_dead")
	defer span.End()

	stream, _, err := d.deadMessage(ctx, seq)

	if err != nil {
		tracing.Fail(span, err)

		return err
	}

	if err := stream.DeleteMsg(ctx, seq); err != nil && !errors.Is(err, jetstream.ErrMsgNotFound) {
		tracing.Fail(span, err)

		return fmt.Errorf("failed to discard dead letter: %w", err)
	}

	return nil
}

// maxScan bounds how many dead letters a page reads into memory to sort them
// by a column other than time.
const maxScan = 5000

// DeadSortColumns are the columns a page of dead letters can be sorted by.
// sequence and failed_at are the order of the stream and are paged straight
// from it, every other column sorts at most maxScan of the oldest dead letters
// in memory.
var DeadSortColumns = []string{"sequence", "queue", "attempts", "failed_at", "size", "error"}

// DeadPage returns one page of the dead letters sorted by a column, with the
// number of dead letters in the stream. An unknown column is an error, the
// default is the sequence, so the oldest come first.
func DeadPage(ctx context.Context, broker Broker, sortBy string, descending bool, offset, limit int) ([]DeadLetter, int64, error) {
	if sortBy == "" {
		sortBy = "sequence"
	}

	if !slices.Contains(DeadSortColumns, sortBy) {
		return nil, 0, fmt.Errorf("cannot sort dead letters by %q", sortBy)
	}

	total, err := broker.CountDead(ctx)

	if err != nil {
		return nil, 0, err
	}

	if sortBy == "sequence" || sortBy == "failed_at" {
		page, err := broker.DeadLetterPage(ctx, offset, limit, descending)

		return page, total, err
	}

	var (
		all    []DeadLetter
		cursor uint64
	)

	for len(all) < maxScan {
		batch, err := broker.DeadLetters(ctx, MaxDeadLetterPage, cursor)

		if err != nil {
			return nil, 0, err
		}

		all = append(all, batch...)

		if len(batch) < MaxDeadLetterPage {
			break
		}

		cursor = batch[len(batch)-1].Sequence
	}

	slices.SortStableFunc(all, func(a, b DeadLetter) int {
		var c int

		switch sortBy {
		case "queue":
			c = strings.Compare(a.Queue, b.Queue)
		case "attempts":
			c = cmp.Compare(a.Attempts, b.Attempts)
		case "size":
			c = cmp.Compare(a.Size, b.Size)
		default:
			c = strings.Compare(a.Error, b.Error)
		}

		if descending {
			return -c
		}

		return c
	})

	offset = max(offset, 0)

	if offset >= len(all) {
		return []DeadLetter{}, total, nil
	}

	end := len(all)

	if limit > 0 {
		end = min(end, offset+limit)
	}

	return all[offset:end], total, nil
}
