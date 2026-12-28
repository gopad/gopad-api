package command

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/gopad/gopad-api/pkg/config"
	"github.com/gopad/gopad-api/pkg/queue"
	"github.com/stretchr/testify/require"
)

func deadBroker(t *testing.T) (queue.Broker, uint64) {
	t.Helper()

	queue.SetRetryDelay(10 * time.Millisecond)
	t.Cleanup(func() { queue.SetRetryDelay(30 * time.Second) })

	broker, err := queue.New(config.Queue{
		Driver:    config.QueueDriverEmbedded,
		Embedded:  config.QueueEmbedded{Store: config.QueueStoreMemory},
		DLQMaxAge: time.Hour,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = broker.Close() })

	ctx := context.Background()

	stop, err := broker.Work(ctx, "mail", func(context.Context, []byte) error {
		return queue.Permanent(errors.New("mailbox full"))
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = stop() })

	require.NoError(t, broker.Enqueue(ctx, "mail", "", []byte("body")))

	require.Eventually(t, func() bool {
		count, err := broker.CountDead(ctx)

		return err == nil && count == 1
	}, 10*time.Second, 20*time.Millisecond)

	letters, err := broker.DeadLetters(ctx, 10, 0)
	require.NoError(t, err)

	return broker, letters[0].Sequence
}

func TestDLQList(t *testing.T) {
	broker, _ := deadBroker(t)
	ctx := context.Background()

	var table bytes.Buffer

	require.NoError(t, dlqList(ctx, &table, broker, "table", 10))
	require.Regexp(t, `SEQUENCE\s+QUEUE\s+ATTEMPTS`, table.String())
	require.Regexp(t, `mail\s+1\s+\S+\s+4\s+mailbox full`, table.String())
	require.NotContains(t, table.String(), "body")

	var out bytes.Buffer

	require.NoError(t, dlqList(ctx, &out, broker, "json", 10))

	var letters []queue.DeadLetter
	require.NoError(t, json.Unmarshal(out.Bytes(), &letters))
	require.Len(t, letters, 1)
	require.Equal(t, "mail", letters[0].Queue)

	require.ErrorContains(t, dlqList(ctx, &out, broker, "yaml", 10), "unknown format")
}

func TestDLQDiscardAndRetry(t *testing.T) {
	broker, seq := deadBroker(t)
	ctx := context.Background()

	var out bytes.Buffer

	require.ErrorContains(t, dlqDiscard(ctx, &out, broker, "abc"), "not a sequence")
	require.ErrorContains(t, dlqRetry(ctx, &out, broker, "0"), "not a sequence")
	require.ErrorContains(t, dlqRetry(ctx, &out, broker, "999"), "does not exist")

	require.NoError(t, dlqDiscard(ctx, &out, broker, "1"))
	require.Contains(t, out.String(), "Discarded dead letter 1")
	require.Equal(t, uint64(1), seq)

	require.ErrorContains(t, dlqDiscard(ctx, &out, broker, "1"), "does not exist")
	require.ErrorContains(t, dlqRetry(ctx, &out, broker, "1"), "does not exist")
}

func TestDLQRetry(t *testing.T) {
	broker, seq := deadBroker(t)

	var out bytes.Buffer

	require.NoError(t, dlqRetry(context.Background(), &out, broker, "1"))
	require.Contains(t, out.String(), "Retried dead letter 1")
	require.Equal(t, uint64(1), seq)
}
