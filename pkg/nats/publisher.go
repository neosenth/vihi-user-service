package nats

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/nats-io/nats.go"
)

type EmailOTPConfig struct {
	FromName      string
	FromEmail     string
	ExpiryMinutes int
	CompanyName   string
}

type SMSOTPConfig struct {
	ExpiryMinutes int
}

type Publisher struct {
	nc               *nats.Conn
	js               nats.JetStreamContext
	emailSubject     string
	smsSubject       string
	userEventSubject string
	emailConfig      *EmailOTPConfig
	smsConfig        *SMSOTPConfig
}

func NewPublisher(servers []string, authToken, emailSubject, smsSubject, userEventSubject string, emailConfig *EmailOTPConfig, smsConfig *SMSOTPConfig) (*Publisher, error) {
	if len(servers) == 0 {
		return nil, fmt.Errorf("no NATS server URL provided")
	}
	natsServers := strings.Join(servers, ",")
	if natsServers == "" {
		return nil, fmt.Errorf("NATS server URL is empty")
	}

	natsOpts := []nats.Option{nats.Name("vihi-user-service-otp-publisher")}
	if token := strings.TrimSpace(authToken); token != "" {
		natsOpts = append(natsOpts, nats.Token(token))
	}
	nc, err := nats.Connect(natsServers, natsOpts...)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to NATS: %w", err)
	}
	js, err := nc.JetStream()
	if err != nil {
		nc.Close()
		return nil, fmt.Errorf("failed to create JetStream context: %w", err)
	}
	return &Publisher{
		nc:               nc,
		js:               js,
		emailSubject:     emailSubject,
		smsSubject:       smsSubject,
		userEventSubject: userEventSubject,
		emailConfig:      emailConfig,
		smsConfig:        smsConfig,
	}, nil
}

// CloudEvents 1.0 envelope for user.events (consistent with video/chat/ixns)
const (
	UserEventTypeFollowCreated            = "vihi.user.follow.created"
	UserEventTypeUnfollowCreated          = "vihi.user.unfollow.created"
	UserEventTypeAccountDeletionScheduled = "vihi.user.account_deletion.scheduled"
	UserEventTypeAccountDeletionCancelled = "vihi.user.account_deletion.cancelled"
	UserEventTypeAccountDeletionPurge     = "vihi.user.account_deletion.purge_requested"
	UserEventTypeDeletionCleanupCompleted = "vihi.user.account_deletion.cleanup_completed"
	UserEventTypeProviderApproved         = "vihi.user.provider_application.approved"
	UserEventTypeProviderRejected         = "vihi.user.provider_application.rejected"
	UserEventSource                       = "/services/user-service"
)

// CloudEventEnvelope is CloudEvents v1.0 structure for user.events
type CloudEventEnvelope struct {
	SpecVersion string          `json:"specversion"`
	Type        string          `json:"type"`
	Source      string          `json:"source"`
	ID          string          `json:"id"`
	Time        time.Time       `json:"time"`
	Data        json.RawMessage `json:"data"`
}

// UserFollowEventData is the payload inside CloudEvent data for follow events
type UserFollowEventData struct {
	EventID             string `json:"event_id"`
	AggregateKey        string `json:"aggregate_key"`
	FollowerID          string `json:"follower_id"`
	FollowingID         string `json:"following_id"`
	ViewerFollowsActor  *bool  `json:"viewer_follows_actor,omitempty"`
	FollowerDisplayName string `json:"follower_display_name,omitempty"`
	FollowerUsername    string `json:"follower_username,omitempty"`
	FollowerAvatarURL   string `json:"follower_avatar_url,omitempty"`
	Timestamp           int64  `json:"timestamp"`
	FollowerCount       int64  `json:"follower_count,omitempty"`
}

// PublishFollowEvent publishes a follow event to user.events as CloudEvents (notification service consumes by type)
func (p *Publisher) PublishFollowEvent(
	ctx context.Context,
	eventID, aggregateKey, followerID, followingID string,
	followerCount int64,
	reciprocalFollowExists *bool,
	followerDisplayName, followerUsername, followerAvatarURL string,
) error {
	if p.userEventSubject == "" {
		return nil
	}
	now := time.Now()
	data := UserFollowEventData{
		EventID:             eventID,
		AggregateKey:        aggregateKey,
		FollowerID:          followerID,
		FollowingID:         followingID,
		ViewerFollowsActor:  reciprocalFollowExists,
		FollowerDisplayName: followerDisplayName,
		FollowerUsername:    followerUsername,
		FollowerAvatarURL:   followerAvatarURL,
		Timestamp:           now.Unix(),
		FollowerCount:       followerCount,
	}
	dataBytes, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("marshal user event data: %w", err)
	}
	ce := CloudEventEnvelope{
		SpecVersion: "1.0",
		Type:        UserEventTypeFollowCreated,
		Source:      UserEventSource,
		ID:          eventID,
		Time:        now,
		Data:        dataBytes,
	}
	value, err := json.Marshal(ce)
	if err != nil {
		return fmt.Errorf("marshal CloudEvent: %w", err)
	}
	msg := &nats.Msg{
		Subject: p.userEventSubject,
		Data:    value,
		Header: nats.Header{
			"X-Message-Key": []string{aggregateKey},
			"Nats-Msg-Id":   []string{ce.ID},
		},
	}
	if _, err := p.js.PublishMsg(msg, nats.Context(ctx)); err != nil {
		return fmt.Errorf("publish user event: %w", err)
	}
	return nil
}

// PublishUnfollowEvent publishes an unfollow event to user.events as CloudEvents (notification service consumes by type)
func (p *Publisher) PublishUnfollowEvent(
	ctx context.Context,
	eventID, aggregateKey, followerID, followingID string,
	reciprocalFollowExists *bool,
) error {
	if p.userEventSubject == "" {
		return nil
	}
	now := time.Now()
	data := UserFollowEventData{
		EventID:            eventID,
		AggregateKey:       aggregateKey,
		FollowerID:         followerID,
		FollowingID:        followingID,
		ViewerFollowsActor: reciprocalFollowExists,
		Timestamp:          now.Unix(),
	}
	dataBytes, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("marshal user event data: %w", err)
	}
	ce := CloudEventEnvelope{
		SpecVersion: "1.0",
		Type:        UserEventTypeUnfollowCreated,
		Source:      UserEventSource,
		ID:          eventID,
		Time:        now,
		Data:        dataBytes,
	}
	value, err := json.Marshal(ce)
	if err != nil {
		return fmt.Errorf("marshal CloudEvent: %w", err)
	}
	msg := &nats.Msg{
		Subject: p.userEventSubject,
		Data:    value,
		Header: nats.Header{
			"X-Message-Key": []string{aggregateKey},
			"Nats-Msg-Id":   []string{ce.ID},
		},
	}
	if _, err := p.js.PublishMsg(msg, nats.Context(ctx)); err != nil {
		return fmt.Errorf("publish user event: %w", err)
	}
	return nil
}

// ProviderApplicationDecisionData is the payload inside the CloudEvent data for
// an admin approve/reject of a become-a-provider application. The notification
// service consumes it and pushes the applicant a localized decision message.
type ProviderApplicationDecisionData struct {
	EventID   string `json:"event_id"`
	UserID    string `json:"user_id"`
	Action    string `json:"action"` // "approve" | "reject"
	Reason    string `json:"reason,omitempty"`
	Timestamp int64  `json:"timestamp"`
}

// PublishProviderApplicationDecision emits an approve/reject decision for a
// provider application to user.events. Best-effort: a nil/unconfigured subject
// is a silent no-op so moderation never hard-depends on NATS.
func (p *Publisher) PublishProviderApplicationDecision(ctx context.Context, eventType, userID, reason string) error {
	if p == nil || p.userEventSubject == "" {
		return nil
	}
	now := time.Now()
	eventID := uuid.New().String()
	action := "approve"
	if eventType == UserEventTypeProviderRejected {
		action = "reject"
	}
	data := ProviderApplicationDecisionData{
		EventID:   eventID,
		UserID:    userID,
		Action:    action,
		Reason:    reason,
		Timestamp: now.Unix(),
	}
	dataBytes, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("marshal provider application event data: %w", err)
	}
	ce := CloudEventEnvelope{
		SpecVersion: "1.0",
		Type:        eventType,
		Source:      UserEventSource,
		ID:          eventID,
		Time:        now,
		Data:        dataBytes,
	}
	value, err := json.Marshal(ce)
	if err != nil {
		return fmt.Errorf("marshal CloudEvent: %w", err)
	}
	msg := &nats.Msg{
		Subject: p.userEventSubject,
		Data:    value,
		Header: nats.Header{
			"X-Message-Key": []string{userID},
			"Nats-Msg-Id":   []string{eventID},
		},
	}
	if _, err := p.js.PublishMsg(msg, nats.Context(ctx)); err != nil {
		return fmt.Errorf("publish provider application event: %w", err)
	}
	return nil
}

func (p *Publisher) PublishAccountDeletionEvent(
	ctx context.Context,
	eventType, eventID, aggregateKey string,
	data map[string]any,
) error {
	if p.userEventSubject == "" {
		return nil
	}
	now := time.Now().UTC()
	dataBytes, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("marshal account deletion event data: %w", err)
	}
	ce := CloudEventEnvelope{
		SpecVersion: "1.0",
		Type:        eventType,
		Source:      UserEventSource,
		ID:          eventID,
		Time:        now,
		Data:        dataBytes,
	}
	value, err := json.Marshal(ce)
	if err != nil {
		return fmt.Errorf("marshal account deletion CloudEvent: %w", err)
	}
	msg := &nats.Msg{
		Subject: p.userEventSubject,
		Data:    value,
		Header: nats.Header{
			"X-Message-Key": []string{aggregateKey},
			"Nats-Msg-Id":   []string{ce.ID},
		},
	}
	if _, err := p.js.PublishMsg(msg, nats.Context(ctx)); err != nil {
		return fmt.Errorf("publish account deletion event: %w", err)
	}
	return nil
}

// Subject publishing uses pre-provisioned JetStream stream mappings.

// SMSOTPMessage represents the SMS OTP message format
type SMSOTPMessage struct {
	Type         string  `json:"type"`
	MessageID    string  `json:"messageId"`
	Timestamp    string  `json:"timestamp"`
	Recipient    string  `json:"recipient"`
	TemplateName string  `json:"templateName"`
	Data         SMSData `json:"data"`
}

type SMSData struct {
	OTP                        string `json:"otp"`
	ExpiryMinutes              int    `json:"expiryMinutes"`
	AndroidSmsRetrieverAppHash string `json:"androidSmsRetrieverAppHash,omitempty"`
}

// EmailOTPMessage represents the Email OTP message format
type EmailOTPMessage struct {
	Type         string    `json:"type"`
	MessageID    string    `json:"messageId"`
	Timestamp    string    `json:"timestamp"`
	Recipient    string    `json:"recipient"`
	Subject      string    `json:"subject"`
	FromName     string    `json:"fromName"`
	FromEmail    string    `json:"fromEmail"`
	TemplateName string    `json:"templateName"`
	Data         EmailData `json:"data"`
}

type EmailData struct {
	OTP           string `json:"otp"`
	UserName      string `json:"userName,omitempty"`
	CompanyName   string `json:"companyName"`
	ExpiryMinutes int    `json:"expiryMinutes"`
}

// PublishSMSOTP publishes an SMS OTP message to NATS.
func (p *Publisher) PublishSMSOTP(ctx context.Context, phone, otp, templateName, androidSmsRetrieverAppHash string) error {
	message := SMSOTPMessage{
		Type:         "sms",
		MessageID:    uuid.New().String(),
		Timestamp:    time.Now().UTC().Format(time.RFC3339),
		Recipient:    phone,
		TemplateName: templateName,
		Data: SMSData{
			OTP:                        otp,
			ExpiryMinutes:              p.smsConfig.ExpiryMinutes,
			AndroidSmsRetrieverAppHash: strings.TrimSpace(androidSmsRetrieverAppHash),
		},
	}

	value, err := json.Marshal(message)
	if err != nil {
		return fmt.Errorf("failed to marshal SMS OTP message: %w", err)
	}

	ce := CloudEventEnvelope{
		SpecVersion: "1.0",
		Type:        "vihi.notification.sms.command",
		Source:      "/services/user-service",
		ID:          message.MessageID,
		Time:        time.Now(), // Using current time, though message has Timestamp string
		Data:        json.RawMessage(value),
	}

	ceBytes, err := json.Marshal(ce)
	if err != nil {
		return fmt.Errorf("failed to marshal CloudEvent: %w", err)
	}

	msg := &nats.Msg{
		Subject: p.smsSubject,
		Data:    ceBytes,
		Header: nats.Header{
			"X-Message-Key": []string{phone},
			"Nats-Msg-Id":   []string{message.MessageID},
		},
	}

	if _, err := p.js.PublishMsg(msg, nats.Context(ctx)); err != nil {
		return fmt.Errorf("failed to publish SMS OTP message: %w", err)
	}

	return nil
}

// PublishEmailOTP publishes an Email OTP message to NATS.
func (p *Publisher) PublishEmailOTP(ctx context.Context, email, userName, otp, templateName, subject string) error {
	message := EmailOTPMessage{
		Type:         "email",
		MessageID:    uuid.New().String(),
		Timestamp:    time.Now().UTC().Format(time.RFC3339),
		Recipient:    email,
		Subject:      subject,
		FromName:     p.emailConfig.FromName,
		FromEmail:    p.emailConfig.FromEmail,
		TemplateName: templateName,
		Data: EmailData{
			OTP:           otp,
			UserName:      userName,
			CompanyName:   p.emailConfig.CompanyName,
			ExpiryMinutes: p.emailConfig.ExpiryMinutes,
		},
	}

	value, err := json.Marshal(message)
	if err != nil {
		return fmt.Errorf("failed to marshal email OTP message: %w", err)
	}

	ce := CloudEventEnvelope{
		SpecVersion: "1.0",
		Type:        "vihi.notification.email.command",
		Source:      "/services/user-service",
		ID:          message.MessageID,
		Time:        time.Now(),
		Data:        json.RawMessage(value),
	}

	ceBytes, err := json.Marshal(ce)
	if err != nil {
		return fmt.Errorf("failed to marshal CloudEvent: %w", err)
	}

	msg := &nats.Msg{
		Subject: p.emailSubject,
		Data:    ceBytes,
		Header: nats.Header{
			"X-Message-Key": []string{email},
			"Nats-Msg-Id":   []string{message.MessageID},
		},
	}

	if _, err := p.js.PublishMsg(msg, nats.Context(ctx)); err != nil {
		return fmt.Errorf("failed to publish email OTP message: %w", err)
	}

	return nil
}

// Ping checks if NATS servers are reachable
func (p *Publisher) Ping(ctx context.Context) error {
	if p == nil || p.nc == nil {
		return fmt.Errorf("NATS connection not initialized")
	}
	if err := p.nc.FlushWithContext(ctx); err != nil {
		return fmt.Errorf("failed to flush NATS connection: %w", err)
	}
	return nil
}

// Close closes the NATS connection
func (p *Publisher) Close() error {
	if p == nil || p.nc == nil {
		return nil
	}
	p.nc.Close()
	return nil
}
