package email

import (
	"context"
	"errors"
	"fmt"
	"time"
)

type Processor struct {
	sender       Sender
	repo         QueueRepository
	MaxAttempts  int
	RetryBackoff time.Duration
}

func NewProcessor(sender Sender, repo QueueRepository) Processor {
	if sender == nil {
		sender = NoopSender{}
	}
	return Processor{sender: sender, repo: repo, MaxAttempts: DefaultMaxDeliveryAttempts, RetryBackoff: time.Minute}
}

func (p Processor) Process(ctx context.Context, now time.Time, limit int) (int, error) {
	if p.repo == nil {
		return 0, fmt.Errorf("email queue repository is required")
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if limit <= 0 {
		limit = 10
	}
	defaultMaxAttempts := p.MaxAttempts
	if defaultMaxAttempts <= 0 {
		defaultMaxAttempts = DefaultMaxDeliveryAttempts
	}
	backoff := p.RetryBackoff
	if backoff <= 0 {
		backoff = time.Minute
	}

	deliveries, err := p.repo.ClaimPendingEmailDeliveries(now, limit)
	if err != nil {
		return 0, err
	}

	processed := 0
	var processingErrors []error
	for i, delivery := range deliveries {
		if ctxErr := ctx.Err(); ctxErr != nil {
			for _, claimed := range deliveries[i:] {
				if err := p.repo.ReleaseEmailDelivery(claimed.ID); err != nil {
					processingErrors = append(processingErrors, fmt.Errorf("release email delivery %d after worker cancellation: %w", claimed.ID, err))
				}
			}
			return processed, errors.Join(processingErrors...)
		}

		attempts := delivery.Attempts + 1
		maxAttempts := defaultMaxAttempts
		if delivery.MaxAttempts > 0 {
			maxAttempts = delivery.MaxAttempts
		}
		if sendErr := p.sender.Send(ctx, delivery.Message); sendErr != nil {
			if ctxErr := ctx.Err(); ctxErr != nil && errors.Is(sendErr, ctxErr) {
				for _, claimed := range deliveries[i:] {
					if err := p.repo.ReleaseEmailDelivery(claimed.ID); err != nil {
						processingErrors = append(processingErrors, fmt.Errorf("release email delivery %d after worker cancellation: %w", claimed.ID, err))
					}
				}
				return processed, errors.Join(processingErrors...)
			}
			if attempts >= maxAttempts {
				if err := p.repo.MarkEmailDeliveryFailed(delivery.ID, sendErr.Error(), now); err != nil {
					processingErrors = append(processingErrors, fmt.Errorf("email delivery %d to %s send failed (%v), then mark failed failed: %w", delivery.ID, delivery.Recipient, sendErr, err))
				}
			} else {
				if err := p.repo.MarkEmailDeliveryRetryable(delivery.ID, sendErr.Error(), now.Add(backoff), now); err != nil {
					processingErrors = append(processingErrors, fmt.Errorf("email delivery %d to %s send failed (%v), then mark retryable failed: %w", delivery.ID, delivery.Recipient, sendErr, err))
				}
			}
			processed++
			continue
		}

		if err := p.repo.MarkEmailDeliverySent(delivery.ID, now); err != nil {
			processingErrors = append(processingErrors, fmt.Errorf("email delivery %d to %s sent but mark sent failed: %w", delivery.ID, delivery.Recipient, err))
		}
		processed++
	}

	return processed, errors.Join(processingErrors...)
}
