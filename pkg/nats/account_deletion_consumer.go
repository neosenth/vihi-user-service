package nats

import (
	"context"
	"encoding/json"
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
	if strings.TrimSpace(authToken) == "" {
		return nil, fmt.Errorf("NATS auth token is empty")
	}
	if strings.TrimSpace(subject) == "" {
		return nil, fmt.Errorf("NATS user event subject is empty")
	}
	if strings.TrimSpace(durable) == "" {
		return nil, fmt.Errorf("NATS durable name is empty")
	}

	nc, err := nats.Connect(strings.Join(servers, ","), nats.Token(authToken), nats.Name("vihi-user-service-account-deletion-consumer"))
	if err != nil {
		return nil, fmt.Errorf("connect to NATS: %w", err)
	}
	js, err := nc.JetStream()
	if err != nil {
		nc.Close()
		return nil, fmt.Errorf("create JetStream context: %w", err)
	}

	sub, err := js.Subscribe(subject, func(msg *nats.Msg) {
		if err := handleAccountDeletionMessage(ctx, msg, handler); err != nil {
			log.Printf("account deletion cleanup event failed: %v", err)
			_ = msg.Nak()
			return
		}
		_ = msg.Ack()
	}, nats.Durable(durable), nats.ManualAck(), nats.DeliverNew(), nats.AckWait(30*time.Second))
	if err != nil {
		nc.Close()
		return nil, fmt.Errorf("subscribe to account deletion cleanup events: %w", err)
	}

	consumer := &AccountDeletionConsumer{nc: nc, sub: sub}
	go func() {
		<-ctx.Done()
		consumer.Close()
	}()
	return consumer, nil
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
