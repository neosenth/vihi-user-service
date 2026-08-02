package nats

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/nats-io/nats.go"
)

type AccountDeletionCleanupCompleted struct {
	UserID        uuid.UUID
	DeletionJobID uuid.UUID
	ServiceName   string
}

type AccountDeletionCleanupHandler func(context.Context, AccountDeletionCleanupCompleted) error

type AccountDeletionConsumer struct {
	nc  *nats.Conn
	sub *nats.Subscription
}

const userEventsStream = "USER_CHAT_EVENTS"

func StartAccountDeletionCleanupConsumer(
	ctx context.Context,
	servers []string,
	authToken string,
	subject string,
	durable string,
	handler AccountDeletionCleanupHandler,
) (*AccountDeletionConsumer, error) {
	if len(servers) == 0 {
		return nil, fmt.Errorf("no NATS server URL provided")
	}
	if strings.TrimSpace(subject) == "" {
		return nil, fmt.Errorf("NATS user event subject is empty")
	}
	if strings.TrimSpace(durable) == "" {
		return nil, fmt.Errorf("NATS durable name is empty")
	}

	natsOpts := []nats.Option{nats.Name("vihi-user-service-account-deletion-consumer")}
	if token := strings.TrimSpace(authToken); token != "" {
		natsOpts = append(natsOpts, nats.Token(token))
	}
	nc, err := nats.Connect(strings.Join(servers, ","), natsOpts...)
	if err != nil {
		return nil, fmt.Errorf("connect to NATS: %w", err)
	}
	js, err := nc.JetStream()
	if err != nil {
		nc.Close()
		return nil, fmt.Errorf("create JetStream context: %w", err)
	}

	sub, err := js.PullSubscribe(subject, durable, nats.BindStream(userEventsStream), nats.ManualAck())
	if err != nil {
		nc.Close()
		return nil, fmt.Errorf("subscribe to account deletion cleanup events: %w", err)
	}

	consumer := &AccountDeletionConsumer{nc: nc, sub: sub}
	go consumer.run(ctx, handler)
	go func() {
		<-ctx.Done()
		consumer.Close()
	}()
	return consumer, nil
}

func (c *AccountDeletionConsumer) run(ctx context.Context, handler AccountDeletionCleanupHandler) {
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		fetchCtx, cancel := context.WithTimeout(ctx, time.Second)
		msgs, err := c.sub.Fetch(1, nats.Context(fetchCtx))
		cancel()
		if err != nil {
			if errors.Is(err, nats.ErrTimeout) || strings.Contains(err.Error(), "timeout") {
				continue
			}
			log.Printf("account deletion cleanup fetch failed: %v", err)
			time.Sleep(time.Second)
			continue
		}
		for _, msg := range msgs {
			done := make(chan struct{})
			go keepMessageInProgress(ctx, msg, done)
			err := handleAccountDeletionMessage(ctx, msg, handler)
			close(done)
			if err != nil {
				log.Printf("account deletion cleanup event failed: %v", err)
				_ = msg.Nak()
				continue
			}
			_ = msg.Ack()
		}
	}
}

func keepMessageInProgress(ctx context.Context, msg *nats.Msg, done <-chan struct{}) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-done:
			return
		case <-ticker.C:
			_ = msg.InProgress()
		}
	}
}

func (c *AccountDeletionConsumer) Close() {
	if c == nil {
		return
	}
	if c.sub != nil {
		_ = c.sub.Drain()
	}
	if c.nc != nil {
		c.nc.Drain()
		c.nc.Close()
	}
}

func handleAccountDeletionMessage(ctx context.Context, msg *nats.Msg, handler AccountDeletionCleanupHandler) error {
	var envelope CloudEventEnvelope
	if err := json.Unmarshal(msg.Data, &envelope); err != nil {
		return fmt.Errorf("unmarshal CloudEvent: %w", err)
	}
	if envelope.Type != UserEventTypeDeletionCleanupCompleted {
		return nil
	}
	var payload struct {
		UserID        string `json:"user_id"`
		DeletionJobID string `json:"deletion_job_id"`
		ServiceName   string `json:"service_name"`
	}
	if err := json.Unmarshal(envelope.Data, &payload); err != nil {
		return fmt.Errorf("unmarshal cleanup data: %w", err)
	}
	userID, err := uuid.Parse(payload.UserID)
	if err != nil {
		return fmt.Errorf("parse cleanup user_id: %w", err)
	}
	jobID, err := uuid.Parse(payload.DeletionJobID)
	if err != nil {
		return fmt.Errorf("parse cleanup deletion_job_id: %w", err)
	}
	return handler(ctx, AccountDeletionCleanupCompleted{
		UserID:        userID,
		DeletionJobID: jobID,
		ServiceName:   payload.ServiceName,
	})
}
