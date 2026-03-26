package models

import (
	"time"

	"github.com/google/uuid"
)

const (
	SupportTicketStatusOpen = "open"

	SupportAttachmentKindImage = "image"
	SupportAttachmentKindVideo = "video"
)

type SupportTicket struct {
	ID          uuid.UUID `db:"id"`
	UserID      uuid.UUID `db:"user_id"`
	Title       string    `db:"title"`
	Description string    `db:"description"`
	Status      string    `db:"status"`
	AppVersion  *string   `db:"app_version"`
	Platform    *string   `db:"platform"`
	Locale      *string   `db:"locale"`
	EntryPoint  *string   `db:"entry_point"`
	CreatedAt   time.Time `db:"created_at"`
	UpdatedAt   time.Time `db:"updated_at"`
}

type SupportTicketAttachment struct {
	ID               uuid.UUID `db:"id"`
	TicketID         uuid.UUID `db:"ticket_id"`
	SortOrder        int       `db:"sort_order"`
	MediaURL         string    `db:"media_url"`
	MediaKind        string    `db:"media_kind"`
	ContentType      string    `db:"content_type"`
	OriginalFilename string    `db:"original_filename"`
	FileSize         int64     `db:"file_size"`
	CreatedAt        time.Time `db:"created_at"`
}

type SupportAttachmentPayload struct {
	MediaURL    string
	MediaKind   string
	ContentType string
	Filename    string
	FileSize    int64
}

type SupportAttachmentUploadSession struct {
	UploadID    string `json:"upload_id"`
	UserID      string `json:"user_id"`
	S3Key       string `json:"s3_key"`
	S3Bucket    string `json:"s3_bucket"`
	ContentType string `json:"content_type"`
	MediaKind   string `json:"media_kind"`
	Filename    string `json:"filename"`
	FileSize    int64  `json:"file_size"`
}

type ConfirmedSupportAttachment struct {
	UserID      string `json:"user_id"`
	MediaURL    string `json:"media_url"`
	MediaKind   string `json:"media_kind"`
	ContentType string `json:"content_type"`
	Filename    string `json:"filename"`
	FileSize    int64  `json:"file_size"`
}
