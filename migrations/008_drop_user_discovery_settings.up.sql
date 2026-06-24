-- The nearby-gig feed discovery-settings feature is removed platform-wide
-- (gig marketplace teardown). Drop the table entirely; its updated_at trigger
-- is dropped automatically with the table.
DROP TABLE IF EXISTS user_discovery_settings;
