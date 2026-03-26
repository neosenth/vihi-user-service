DROP INDEX IF EXISTS idx_support_ticket_attachments_ticket_sort;
DROP INDEX IF EXISTS idx_support_tickets_status_created_at;
DROP INDEX IF EXISTS idx_support_tickets_user_created_at;

DROP TABLE IF EXISTS support_ticket_attachments;
DROP TABLE IF EXISTS support_tickets;
