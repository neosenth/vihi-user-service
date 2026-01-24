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
	writer      *kafka.Writer
	emailTopic  string
	smsTopic    string
	emailConfig *EmailOTPConfig
	smsConfig   *SMSOTPConfig
}

func NewOTPPublisher(brokers []string, emailTopic, smsTopic string, emailConfig *EmailOTPConfig, smsConfig *SMSOTPConfig) (*OTPPublisher, error) {
	if len(brokers) == 0 {
		return nil, fmt.Errorf("no brokers provided")
	}

	// Ensure topics exist
	topics := []string{emailTopic, smsTopic}
	if err := ensureTopics(brokers, topics); err != nil {
		return nil, fmt.Errorf("failed to ensure topics: %w", err)
	}

	writer := &kafka.Writer{
		Addr:     kafka.TCP(brokers...),
		Balancer: &kafka.LeastBytes{},
	}
	return &OTPPublisher{
		writer:      writer,
		emailTopic:  emailTopic,
		smsTopic:    smsTopic,
		emailConfig: emailConfig,
		smsConfig:   smsConfig,
	}, nil
}

// ensureTopics checks if topics exist and creates only the missing ones
// ensureTopics checks if topics exist and creates only the missing ones
func ensureTopics(brokers []string, topics []string) error {
	// Dial the first broker to check existing topics
	conn, err := kafka.Dial("tcp", brokers[0])
	if err != nil {
		return fmt.Errorf("failed to dial broker: %w", err)
	}
	defer conn.Close()

	// Get list of existing partitions (and thus topics)
	partitions, err := conn.ReadPartitions()
	if err != nil {
		return fmt.Errorf("failed to read partitions: %w", err)
	}

	existingTopics := make(map[string]bool)
	for _, p := range partitions {
		existingTopics[p.Topic] = true
	}

	// Identify missing topics
	var missingTopics []string
	seen := make(map[string]bool)
	for _, topic := range topics {
		if topic == "" {
			continue
		}
		if !existingTopics[topic] && !seen[topic] {
			missingTopics = append(missingTopics, topic)
			seen[topic] = true
		}
	}

	if len(missingTopics) == 0 {
		return nil
	}

	// Use kafka.Client to create topics (handles controller discovery automatically)
	client := &kafka.Client{
		Addr:    kafka.TCP(brokers...),
		Timeout: 10 * time.Second,
	}

	var topicConfigs []kafka.TopicConfig
	for _, topic := range missingTopics {
		topicConfigs = append(topicConfigs, kafka.TopicConfig{
			Topic:             topic,
			NumPartitions:     3,
			ReplicationFactor: 1,
		})
	}

	resp, err := client.CreateTopics(context.Background(), &kafka.CreateTopicsRequest{
		Topics: topicConfigs,
	})
	if err != nil {
		return fmt.Errorf("failed to create topics: %w", err)
	}

	// Check for individual topic errors
	for _, err := range resp.Errors {
		if err != nil {
			// If topic already exists, ignore it (race condition)
			if kErr, ok := err.(kafka.Error); ok && kErr == kafka.TopicAlreadyExists {
				continue
			}
			return fmt.Errorf("failed to create topic: %w", err)
		}
	}

	return nil
}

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

	msg := kafka.Message{
		Topic: p.smsTopic,
		Key:   []byte(phone),
		Value: value,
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

	msg := kafka.Message{
		Topic: p.emailTopic,
		Key:   []byte(email),
		Value: value,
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
