package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/grokbot"
)

func validateRuntimeConnection(item domain.RuntimeConnection) error {
	if strings.TrimSpace(item.ID) == "" || strings.TrimSpace(item.Runtime) == "" || strings.TrimSpace(item.Transport) == "" {
		return fmt.Errorf("runtime connection id, runtime, and transport are required")
	}
	switch item.Runtime {
	case "hermes":
		if strings.TrimSpace(item.CallbackBaseURL) != "" || strings.TrimSpace(item.CallbackStore) != "" {
			return fmt.Errorf("callback_base_url and callback_store must be empty on a non-grok-bot runtime connection")
		}
		if item.Transport != "local" && item.Transport != "gateway" {
			return fmt.Errorf("unsupported runtime transport %q", item.Transport)
		}
		if item.Transport == "gateway" && strings.TrimSpace(item.URL) == "" && item.CredentialSource != "hermes_desktop" {
			return fmt.Errorf("gateway runtime connection requires a URL or Hermes Desktop import")
		}
		switch item.CredentialSource {
		case "", "hermes_desktop":
		case "environment", "file":
			if strings.TrimSpace(item.CredentialRef) == "" {
				return fmt.Errorf("credential_ref is required for %s credentials", item.CredentialSource)
			}
		default:
			return fmt.Errorf("unsupported credential source %q", item.CredentialSource)
		}
	case "grok-bot":
		if item.Transport != "webhook" {
			return fmt.Errorf("grok-bot runtime transport must be webhook")
		}
		if strings.TrimSpace(item.URL) == "" {
			return fmt.Errorf("webhook URL is required for a grok-bot runtime connection")
		}
		if err := grokbot.ValidateWebhookURL(item.URL); err != nil {
			return err
		}
		switch item.CredentialSource {
		case "environment", "file":
			if strings.TrimSpace(item.CredentialRef) == "" {
				return fmt.Errorf("credential_ref is required for %s credentials", item.CredentialSource)
			}
		default:
			return fmt.Errorf("grok-bot credential_source must be environment or file")
		}
		if item.TimeoutSeconds < 0 {
			return fmt.Errorf("timeout_seconds must be zero or positive")
		}
		if storeJSON := strings.TrimSpace(item.CallbackStore); storeJSON != "" {
			config, _, err := grokbot.ParseCallbackStore(json.RawMessage(storeJSON))
			if err != nil {
				return fmt.Errorf("callback_store must be a JSON object with supported polling fields")
			}
			if config.Kind == "http" && strings.TrimSpace(config.StatusURL) != "" {
				if err := grokbot.ValidateStatusURL(config.StatusURL); err != nil {
					return err
				}
			}
		}
		if base := strings.TrimSpace(item.CallbackBaseURL); base != "" {
			if err := grokbot.ValidateCallbackOrigin(base); err != nil {
				return err
			}
		}
		if !grokBotHasCompletionPath(item) {
			return fmt.Errorf("grok-bot callback_base_url or an http callback_store status_url is required")
		}
	default:
		return fmt.Errorf("unsupported runtime %q", item.Runtime)
	}
	if item.MaxConcurrentRuns < 0 {
		return fmt.Errorf("runtime connection max_concurrent_runs cannot be negative")
	}
	return nil
}

func (d *DB) CreateRuntimeConnection(ctx context.Context, item domain.RuntimeConnection, now time.Time) error {
	if err := validateRuntimeConnection(item); err != nil {
		return err
	}
	if item.MaxConcurrentRuns == 0 {
		item.MaxConcurrentRuns = 1
	}
	_, err := d.db.ExecContext(ctx, `INSERT INTO runtime_connections (
id, runtime, transport, url, credential_source, credential_ref, desktop_config_path,
callback_base_url, timeout_seconds, callback_store, max_concurrent_runs, created_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, item.ID, item.Runtime, item.Transport, item.URL,
		item.CredentialSource, item.CredentialRef, item.DesktopConfigPath, item.CallbackBaseURL,
		item.TimeoutSeconds, item.CallbackStore, item.MaxConcurrentRuns, formatTime(now))
	if err != nil {
		return fmt.Errorf("create runtime connection: %w", err)
	}
	return nil
}

func (d *DB) ListRuntimeConnections(ctx context.Context) ([]domain.RuntimeConnection, error) {
	rows, err := d.db.QueryContext(ctx, `SELECT id, runtime, transport, url, credential_source,
credential_ref, desktop_config_path, callback_base_url, timeout_seconds, callback_store,
max_concurrent_runs, created_at FROM runtime_connections ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list runtime connections: %w", err)
	}
	defer rows.Close()
	var result []domain.RuntimeConnection
	for rows.Next() {
		item, err := scanRuntimeConnection(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

func scanRuntimeConnection(row scanner) (domain.RuntimeConnection, error) {
	var item domain.RuntimeConnection
	var created string
	if err := row.Scan(&item.ID, &item.Runtime, &item.Transport, &item.URL, &item.CredentialSource,
		&item.CredentialRef, &item.DesktopConfigPath, &item.CallbackBaseURL, &item.TimeoutSeconds,
		&item.CallbackStore, &item.MaxConcurrentRuns, &created); err != nil {
		return domain.RuntimeConnection{}, fmt.Errorf("scan runtime connection: %w", err)
	}
	var err error
	item.CreatedAt, err = parseStoredTime(created)
	return item, err
}

func (d *DB) GetRuntimeConnection(ctx context.Context, id string) (domain.RuntimeConnection, error) {
	item, err := scanRuntimeConnection(d.db.QueryRowContext(ctx, `SELECT id, runtime, transport, url,
credential_source, credential_ref, desktop_config_path, callback_base_url, timeout_seconds,
callback_store, max_concurrent_runs, created_at
FROM runtime_connections WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return domain.RuntimeConnection{}, ErrNotFound
	}
	return item, err
}

func (d *DB) UpdateRuntimeConnection(ctx context.Context, item domain.RuntimeConnection) error {
	return d.updateRuntimeConnection(ctx, item, nil)
}

// UpdateRuntimeConnectionIfRoutingUnchanged writes item only when the stored
// routing fields still equal expected. A paired-device update uses this so a
// concurrent owner change cannot be replaced by the copy read before the write.
func (d *DB) UpdateRuntimeConnectionIfRoutingUnchanged(ctx context.Context, item, expected domain.RuntimeConnection) error {
	return d.updateRuntimeConnection(ctx, item, &expected)
}

func (d *DB) updateRuntimeConnection(ctx context.Context, item domain.RuntimeConnection, expected *domain.RuntimeConnection) error {
	if err := validateRuntimeConnection(item); err != nil {
		return err
	}
	if item.MaxConcurrentRuns == 0 {
		item.MaxConcurrentRuns = 1
	}
	query := `UPDATE runtime_connections SET runtime = ?, transport = ?,
url = ?, credential_source = ?, credential_ref = ?, desktop_config_path = ?,
callback_base_url = ?, timeout_seconds = ?, callback_store = ?,
max_concurrent_runs = ? WHERE id = ?`
	args := []any{item.Runtime, item.Transport, item.URL,
		item.CredentialSource, item.CredentialRef, item.DesktopConfigPath, item.CallbackBaseURL,
		item.TimeoutSeconds, item.CallbackStore, item.MaxConcurrentRuns, item.ID}
	if expected != nil {
		query += ` AND runtime = ? AND transport = ? AND url = ? AND credential_source = ?
AND credential_ref = ? AND desktop_config_path = ? AND callback_base_url = ?
AND timeout_seconds = ? AND callback_store = ? AND max_concurrent_runs = ?`
		args = append(args, expected.Runtime, expected.Transport, expected.URL, expected.CredentialSource,
			expected.CredentialRef, expected.DesktopConfigPath, expected.CallbackBaseURL,
			expected.TimeoutSeconds, expected.CallbackStore, expected.MaxConcurrentRuns)
	}
	result, err := d.db.ExecContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("update runtime connection: %w", err)
	}
	if rows, _ := result.RowsAffected(); rows != 1 {
		if expected != nil {
			if _, getErr := d.GetRuntimeConnection(ctx, item.ID); getErr == nil {
				return fmt.Errorf("%w: runtime connection %q changed during update", ErrConflict, item.ID)
			}
		}
		return fmt.Errorf("%w: runtime connection %q", ErrNotFound, item.ID)
	}
	return nil
}

func grokBotHasCompletionPath(item domain.RuntimeConnection) bool {
	if strings.TrimSpace(item.CallbackBaseURL) != "" {
		return true
	}
	config, _, err := grokbot.ParseCallbackStore(json.RawMessage(strings.TrimSpace(item.CallbackStore)))
	return err == nil && config.Kind == "http" && strings.TrimSpace(config.StatusURL) != ""
}

func (d *DB) DeleteRuntimeConnection(ctx context.Context, id string) error {
	var references int
	if err := d.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM agent_contexts WHERE runtime_connection_id = ?`, id,
	).Scan(&references); err != nil {
		return fmt.Errorf("check runtime connection references: %w", err)
	}
	if references > 0 {
		return fmt.Errorf("%w: runtime connection %q has agent contexts", ErrConflict, id)
	}
	result, err := d.db.ExecContext(ctx, `DELETE FROM runtime_connections WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete runtime connection: %w", err)
	}
	if rows, _ := result.RowsAffected(); rows != 1 {
		return fmt.Errorf("%w: runtime connection %q", ErrNotFound, id)
	}
	return nil
}

func validateAgentContext(item domain.AgentContext) error {
	if strings.TrimSpace(item.ID) == "" || strings.TrimSpace(item.RuntimeConnectionID) == "" {
		return fmt.Errorf("agent context id and runtime connection are required")
	}
	if item.SessionMode != "isolated" && item.SessionMode != "persistent" {
		return fmt.Errorf("agent context session_mode must be isolated or persistent")
	}
	if item.MaxConcurrentRuns < 0 {
		return fmt.Errorf("agent context max_concurrent_runs cannot be negative")
	}
	return nil
}

func (d *DB) CreateAgentContext(ctx context.Context, item domain.AgentContext, now time.Time) error {
	if item.SessionMode == "" {
		item.SessionMode = "isolated"
	}
	if err := validateAgentContext(item); err != nil {
		return err
	}
	if item.MaxConcurrentRuns == 0 {
		item.MaxConcurrentRuns = 1
	}
	_, err := d.db.ExecContext(ctx, `INSERT INTO agent_contexts (
id, runtime_connection_id, profile, agent, project, working_directory, session_mode,
max_concurrent_runs, created_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, item.ID, item.RuntimeConnectionID, item.Profile, item.Agent,
		item.Project, item.WorkingDirectory, item.SessionMode, item.MaxConcurrentRuns, formatTime(now))
	if err != nil {
		return fmt.Errorf("create agent context: %w", err)
	}
	return nil
}

func scanAgentContext(row scanner) (domain.AgentContext, error) {
	var item domain.AgentContext
	var created string
	if err := row.Scan(&item.ID, &item.RuntimeConnectionID, &item.Profile, &item.Agent, &item.Project,
		&item.WorkingDirectory, &item.SessionMode, &item.MaxConcurrentRuns, &created); err != nil {
		return domain.AgentContext{}, fmt.Errorf("scan agent context: %w", err)
	}
	var err error
	item.CreatedAt, err = parseStoredTime(created)
	return item, err
}

func (d *DB) GetAgentContext(ctx context.Context, id string) (domain.AgentContext, error) {
	item, err := scanAgentContext(d.db.QueryRowContext(ctx, `SELECT id, runtime_connection_id, profile,
agent, project, working_directory, session_mode, max_concurrent_runs, created_at
FROM agent_contexts WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return domain.AgentContext{}, ErrNotFound
	}
	return item, err
}

func (d *DB) ListAgentContexts(ctx context.Context) ([]domain.AgentContext, error) {
	rows, err := d.db.QueryContext(ctx, `SELECT id, runtime_connection_id, profile, agent, project,
working_directory, session_mode, max_concurrent_runs, created_at FROM agent_contexts ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list agent contexts: %w", err)
	}
	defer rows.Close()
	var result []domain.AgentContext
	for rows.Next() {
		item, err := scanAgentContext(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

func (d *DB) UpdateAgentContext(ctx context.Context, item domain.AgentContext) error {
	if err := validateAgentContext(item); err != nil {
		return err
	}
	if item.MaxConcurrentRuns == 0 {
		item.MaxConcurrentRuns = 1
	}
	result, err := d.db.ExecContext(ctx, `UPDATE agent_contexts SET runtime_connection_id = ?,
profile = ?, agent = ?, project = ?, working_directory = ?, session_mode = ?,
max_concurrent_runs = ? WHERE id = ?`, item.RuntimeConnectionID, item.Profile, item.Agent,
		item.Project, item.WorkingDirectory, item.SessionMode, item.MaxConcurrentRuns, item.ID)
	if err != nil {
		return fmt.Errorf("update agent context: %w", err)
	}
	if rows, _ := result.RowsAffected(); rows != 1 {
		return fmt.Errorf("%w: agent context %q", ErrNotFound, item.ID)
	}
	return nil
}

func (d *DB) DeleteAgentContext(ctx context.Context, id string) error {
	var references int
	if err := d.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM execution_profiles WHERE agent_context_id = ?`, id,
	).Scan(&references); err != nil {
		return fmt.Errorf("check agent context references: %w", err)
	}
	if references > 0 {
		return fmt.Errorf("%w: agent context %q has execution profiles", ErrConflict, id)
	}
	result, err := d.db.ExecContext(ctx, `DELETE FROM agent_contexts WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete agent context: %w", err)
	}
	if rows, _ := result.RowsAffected(); rows != 1 {
		return fmt.Errorf("%w: agent context %q", ErrNotFound, id)
	}
	return nil
}

func (d *DB) UpdateRunExternal(ctx context.Context, runID string, external domain.ExternalRun) error {
	result, err := d.db.ExecContext(ctx, `UPDATE runs SET runtime_connection_id = ?,
external_run_id = ?, external_session_id = ? WHERE id = ? AND state IN ('preparing', 'running')`,
		external.RuntimeConnectionID, external.RunID, external.SessionID, runID)
	if err != nil {
		return fmt.Errorf("record external run: %w", err)
	}
	if rows, _ := result.RowsAffected(); rows != 1 {
		return fmt.Errorf("%w: active run %q", ErrNotFound, runID)
	}
	return nil
}
