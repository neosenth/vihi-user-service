package repository

import (
	"context"
	"database/sql"

	"vihi-user-service/internal/models"

	"github.com/google/uuid"
)

type SupportTicketRepository interface {
	Create(ctx context.Context, ticket *models.SupportTicket, attachments []*models.SupportTicketAttachment) error
}

type supportTicketRepository struct {
	db *sql.DB
}

func NewSupportTicketRepository(db *sql.DB) SupportTicketRepository {
	return &supportTicketRepository{db: db}
}

func (r *supportTicketRepository) Create(ctx context.Context, ticket *models.SupportTicket, attachments []*models.SupportTicketAttachment) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	const insertTicket = `
		INSERT INTO support_tickets (
			id, user_id, title, description, status, app_version, platform, locale, entry_point, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
	`
	if _, err := tx.ExecContext(
		ctx,
		insertTicket,
		ticket.ID,
		ticket.UserID,
		ticket.Title,
		ticket.Description,
		ticket.Status,
		ticket.AppVersion,
		ticket.Platform,
		ticket.Locale,
		ticket.EntryPoint,
		ticket.CreatedAt,
		ticket.UpdatedAt,
	); err != nil {
		return err
	}

	if len(attachments) == 0 {
		return tx.Commit()
	}

	const insertAttachment = `
		INSERT INTO support_ticket_attachments (
			id, ticket_id, sort_order, media_url, media_kind, content_type, original_filename, file_size, created_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
	`
	for i, attachment := range attachments {
		if attachment == nil {
			continue
		}
		if attachment.ID == uuid.Nil {
			attachment.ID = uuid.New()
		}
		attachment.TicketID = ticket.ID
		attachment.SortOrder = i
		if _, err := tx.ExecContext(
			ctx,
			insertAttachment,
			attachment.ID,
			attachment.TicketID,
			attachment.SortOrder,
			attachment.MediaURL,
			attachment.MediaKind,
			attachment.ContentType,
			attachment.OriginalFilename,
			attachment.FileSize,
			attachment.CreatedAt,
		); err != nil {
			return err
		}
	}

	return tx.Commit()
}
