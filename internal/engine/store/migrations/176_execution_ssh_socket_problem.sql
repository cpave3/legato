-- Re-serving SSH agent sockets after a restart (LEG-720): why the channel
-- host could not serve a running execution's SSH agent socket again, so its
-- ssh logins fail until the agent is reloaded. '' while it is served. The
-- Attention producer credential_channels reads it, so every process on the
-- data folder shows the item the serving process found.
ALTER TABLE executions ADD COLUMN ssh_socket_problem TEXT NOT NULL DEFAULT '';
