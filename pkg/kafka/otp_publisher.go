package kafka

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/segmentio/kafka-go"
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

type OTPPublisher struct {
	writer         *kafka.Writer
	emailTopic     string
	smsTopic       string
	userEventTopic string
	emailConfig    *EmailOTPConfig
	smsConfig      *SMSOTPConfig
}

func NewOTPPublisher(brokers []string, emailTopic, smsTopic, userEventTopic string, emailConfig *EmailOTPConfig, smsConfig *SMSOTPConfig) (*OTPPublisher, error) {
	if len(brokers) == 0 {
		return nil, fmt.Errorf("no brokers provided")
	}

	writer := &kafka.Writer{
		Addr:     kafka.TCP(brokers...),
		Balancer: &kafka.LeastBytes{},
	}
	return &OTPPublisher{
		writer:         writer,
		emailTopic:     emailTopic,
		smsTopic:       smsTopic,
		userEventTopic: userEventTopic,
		emailConfig:    emailConfig,
		smsConfig:      smsConfig,
	}, nil
}

// CloudEvents 1.0 envelope for user.events (consistent with video/chat/ixns)
const (
	UserEventTypeFollowCreated = "vihi.user.follow.created"
	UserEventSource            = "/services/user-service"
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
	FollowerID          string `json:"follower_id"`
	FollowingID         string `json:"following_id"`
	FollowerDisplayName string `json:"follower_display_name,omitempty"`
	FollowerUsername    string `json:"follower_username,omitempty"`
	FollowerAvatarURL   string `json:"follower_avatar_url,omitempty"`
	Timestamp           int64  `json:"timestamp"`
	FollowerCount       int64  `json:"follower_count,omitempty"`
}

// PublishFollowEvent publishes a follow event to user.events as CloudEvents (notification service consumes by type)
func (p *OTPPublisher) PublishFollowEvent(
	ctx context.Context,
	followerID, followingID string,
	followerCount int64,
	followerDisplayName, followerUsername, followerAvatarURL string,
) error {
	if p.userEventTopic == "" {
		return nil
	}
	data := UserFollowEventData{
		FollowerID:          followerID,
		FollowingID:         followingID,
		FollowerDisplayName: followerDisplayName,
		FollowerUsername:    followerUsername,
		FollowerAvatarURL:   followerAvatarURL,
		Timestamp:           time.Now().Unix(),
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
		ID:          uuid.New().String(),
		Time:        time.Now(),
		Data:        dataBytes,
	}
	value, err := json.Marshal(ce)
	if err != nil {
		return fmt.Errorf("marshal CloudEvent: %w", err)
	}
	msg := kafka.Message{
		Topic: p.userEventTopic,
		Key:   []byte(followingID),
		Value: value,
	}
	if err := p.writer.WriteMessages(ctx, msg); err != nil {
		return fmt.Errorf("publish user event: %w", err)
	}
	return nil
}

// ensureTopics checks if topics exist and creates only the missing ones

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
	OTP           string `json:"otp"`
	ExpiryMinutes int    `json:"expiryMinutes"`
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

// PublishSMSOTP publishes an SMS OTP message to Kafka
func (p *OTPPublisher) PublishSMSOTP(ctx context.Context, phone, otp, templateName string) error {
	message := SMSOTPMessage{
		Type:         "sms",
		MessageID:    uuid.New().String(),
		Timestamp:    time.Now().UTC().Format(time.RFC3339),
		Recipient:    phone,
		TemplateName: templateName,
		Data: SMSData{
			OTP:           otp,
			ExpiryMinutes: p.smsConfig.ExpiryMinutes,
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

	msg := kafka.Message{
		Topic: p.smsTopic,
		Key:   []byte(phone),
		Value: ceBytes,
	}

	if err := p.writer.WriteMessages(ctx, msg); err != nil {
		return fmt.Errorf("failed to publish SMS OTP message: %w", err)
	}

	return nil
}

// PublishEmailOTP publishes an Email OTP message to Kafka
func (p *OTPPublisher) PublishEmailOTP(ctx context.Context, email, userName, otp, templateName, subject string) error {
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

	msg := kafka.Message{
		Topic: p.emailTopic,
		Key:   []byte(email),
		Value: ceBytes,
	}

	if err := p.writer.WriteMessages(ctx, msg); err != nil {
		return fmt.Errorf("failed to publish email OTP message: %w", err)
	}

	return nil
}

// Ping checks if Kafka brokers are reachable
func (p *OTPPublisher) Ping(ctx context.Context) error {
	conn, err := kafka.DialContext(ctx, "tcp", p.writer.Addr.String())
	if err != nil {
		return fmt.Errorf("failed to connect to Kafka: %w", err)
	}
	defer conn.Close()

	_, err = conn.Brokers()
	if err != nil {
		return fmt.Errorf("failed to get Kafka brokers: %w", err)
	}

	return nil
}

// Close closes the Kafka writer
func (p *OTPPublisher) Close() error {
	return p.writer.Close()
}
