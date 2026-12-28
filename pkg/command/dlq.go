package command

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"text/tabwriter"
	"time"

	"github.com/gopad/gopad-api/pkg/command/common"
	"github.com/gopad/gopad-api/pkg/command/flags"
	"github.com/gopad/gopad-api/pkg/config"
	"github.com/gopad/gopad-api/pkg/queue"
	"github.com/spf13/cobra"
)

var (
	dlqCmd = &cobra.Command{
		Use:   "dlq",
		Short: "Work with the dead letters of the job queue",
		Long: `Lists, retries and discards the jobs that gave up: they failed all their
deliveries, failed permanently or never returned a result. The commands talk
to the queue directly, with the same --queue-* flags as the server. With the
embedded queue stop the server first, its state directory cannot be shared by
two processes; with an external queue the commands run next to a running
server.`,
		Args: cobra.NoArgs,
	}

	dlqListCmd = &cobra.Command{
		Use:   "list",
		Short: "List the dead letters",
		Run:   dlqListAction,
		Args:  cobra.NoArgs,
	}

	dlqRetryCmd = &cobra.Command{
		Use:   "retry <sequence>",
		Short: "Put a dead letter back on its queue as a new job",
		Run:   dlqRetryAction,
		Args:  cobra.ExactArgs(1),
	}

	dlqDiscardCmd = &cobra.Command{
		Use:   "discard <sequence>",
		Short: "Remove a dead letter without retrying it",
		Run:   dlqDiscardAction,
		Args:  cobra.ExactArgs(1),
	}

	dlqFormat string
	dlqLimit  int
)

func init() {
	rootCmd.AddCommand(dlqCmd)

	dlqCmd.AddCommand(dlqListCmd, dlqRetryCmd, dlqDiscardCmd)

	flags.Queue(dlqCmd, config.Defaults())

	dlqListCmd.Flags().StringVar(&dlqFormat, "format", "table", "Output format, table or json")
	dlqListCmd.Flags().IntVar(&dlqLimit, "limit", queue.MaxDeadLetterPage, "Most dead letters to list")
}

func openQueue() queue.Broker {
	broker, err := queue.New(cfg.Queue)

	if err != nil {
		common.Fail(err, "Failed to setup queue")
	}

	return broker
}

func dlqListAction(ccmd *cobra.Command, _ []string) {
	broker := openQueue()
	defer func() { _ = broker.Close() }()

	if err := dlqList(ccmd.Context(), ccmd.OutOrStdout(), broker, dlqFormat, dlqLimit); err != nil {
		common.Fail(err, "Failed to list the dead letters")
	}
}

func dlqRetryAction(ccmd *cobra.Command, args []string) {
	broker := openQueue()
	defer func() { _ = broker.Close() }()

	if err := dlqRetry(ccmd.Context(), ccmd.OutOrStdout(), broker, args[0]); err != nil {
		common.Fail(err, "Failed to retry the dead letter")
	}
}

func dlqDiscardAction(ccmd *cobra.Command, args []string) {
	broker := openQueue()
	defer func() { _ = broker.Close() }()

	if err := dlqDiscard(ccmd.Context(), ccmd.OutOrStdout(), broker, args[0]); err != nil {
		common.Fail(err, "Failed to discard the dead letter")
	}
}

// dlqList prints the dead letters, oldest first, never their payload.
func dlqList(ctx context.Context, w io.Writer, broker queue.Broker, format string, limit int) error {
	letters, err := broker.DeadLetters(ctx, limit, 0)

	if err != nil {
		return err
	}

	switch format {
	case "json":
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")

		return enc.Encode(letters)
	case "table":
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)

		_, _ = fmt.Fprintln(tw, "SEQUENCE\tQUEUE\tATTEMPTS\tFAILED AT\tSIZE\tERROR")

		for _, letter := range letters {
			_, _ = fmt.Fprintf(
				tw,
				"%d\t%s\t%d\t%s\t%d\t%s\n",
				letter.Sequence,
				letter.Queue,
				letter.Attempts,
				letter.FailedAt.Format(time.RFC3339),
				letter.Size,
				letter.Error,
			)
		}

		return tw.Flush()
	}

	return fmt.Errorf("unknown format %q, use table or json", format)
}

func parseSequence(raw string) (uint64, error) {
	seq, err := strconv.ParseUint(raw, 10, 64)

	if err != nil || seq == 0 {
		return 0, fmt.Errorf("%q is not a sequence of a dead letter", raw)
	}

	return seq, nil
}

// dlqRetry puts one dead letter back on its queue.
func dlqRetry(ctx context.Context, w io.Writer, broker queue.Broker, raw string) error {
	seq, err := parseSequence(raw)

	if err != nil {
		return err
	}

	if err := broker.RetryDead(ctx, seq); err != nil {
		if errors.Is(err, queue.ErrDeadLetterNotFound) {
			return fmt.Errorf("dead letter %d does not exist", seq)
		}

		return err
	}

	_, _ = fmt.Fprintf(w, "Retried dead letter %d\n", seq)

	return nil
}

// dlqDiscard removes one dead letter.
func dlqDiscard(ctx context.Context, w io.Writer, broker queue.Broker, raw string) error {
	seq, err := parseSequence(raw)

	if err != nil {
		return err
	}

	if err := broker.DiscardDead(ctx, seq); err != nil {
		if errors.Is(err, queue.ErrDeadLetterNotFound) {
			return fmt.Errorf("dead letter %d does not exist", seq)
		}

		return err
	}

	_, _ = fmt.Fprintf(w, "Discarded dead letter %d\n", seq)

	return nil
}
