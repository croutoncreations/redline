package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

const bankedResetSettingsSchema = `
CREATE TABLE IF NOT EXISTS banked_reset_settings (
    provider_account_id TEXT PRIMARY KEY,
    login TEXT NOT NULL,
    on_expiry TEXT NOT NULL CHECK(on_expiry IN ('off', 'notify', 'redeem')),
    redeem_lead TEXT NOT NULL,
    remind_before_json TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
`

// BankedResetSettings is one account's saved override of the config file's
// banked_resets block. It always holds all three values, so a later config
// edit cannot change part of what was saved. Durations are Go duration text.
type BankedResetSettings struct {
	ProviderAccountID string
	// Login is where the account signed in when these were saved
	// (config.MeteringIdentity). Account IDs can be reused.
	Login        string
	OnExpiry     string
	RedeemLead   string
	RemindBefore []string
	UpdatedAt    time.Time
}

// BankedResetSettings returns an account's override, or ErrNotFound when the
// config file applies.
func (d *DB) BankedResetSettings(ctx context.Context, provider string) (BankedResetSettings, error) {
	settings := BankedResetSettings{ProviderAccountID: provider}
	var remindBefore, updatedAt string
	err := d.db.QueryRowContext(ctx, `SELECT login, on_expiry, redeem_lead, remind_before_json, updated_at
FROM banked_reset_settings WHERE provider_account_id = ?`, provider).
		Scan(&settings.Login, &settings.OnExpiry, &settings.RedeemLead, &remindBefore, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return BankedResetSettings{}, ErrNotFound
	}
	if err != nil {
		return BankedResetSettings{}, fmt.Errorf("read banked reset settings: %w", err)
	}
	if err := json.Unmarshal([]byte(remindBefore), &settings.RemindBefore); err != nil {
		return BankedResetSettings{}, fmt.Errorf("decode banked reset reminders: %w", err)
	}
	if settings.UpdatedAt, err = parseStoredTimeField("banked reset settings update time", updatedAt); err != nil {
		return BankedResetSettings{}, err
	}
	return settings, nil
}

// SaveBankedResetSettings stores or replaces an account's override.
func (d *DB) SaveBankedResetSettings(ctx context.Context, settings BankedResetSettings) error {
	if settings.ProviderAccountID == "" || settings.Login == "" || settings.RedeemLead == "" || settings.UpdatedAt.IsZero() {
		return fmt.Errorf("banked reset settings account, login, redeem lead, and update time are required")
	}
	remindBefore := settings.RemindBefore
	if remindBefore == nil {
		remindBefore = []string{}
	}
	encoded, err := json.Marshal(remindBefore)
	if err != nil {
		return fmt.Errorf("encode banked reset reminders: %w", err)
	}
	if _, err := d.db.ExecContext(ctx, `INSERT INTO banked_reset_settings (
provider_account_id, login, on_expiry, redeem_lead, remind_before_json, updated_at
) VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT(provider_account_id) DO UPDATE SET login = excluded.login, on_expiry = excluded.on_expiry,
redeem_lead = excluded.redeem_lead, remind_before_json = excluded.remind_before_json,
updated_at = excluded.updated_at`,
		settings.ProviderAccountID, settings.Login, settings.OnExpiry, settings.RedeemLead, string(encoded), formatTime(settings.UpdatedAt)); err != nil {
		return fmt.Errorf("save banked reset settings: %w", err)
	}
	return nil
}

// ClearBankedResetSettings removes an account's override so the config file
// applies again. Clearing an account without one is not an error.
func (d *DB) ClearBankedResetSettings(ctx context.Context, provider string) error {
	if _, err := d.db.ExecContext(ctx, `DELETE FROM banked_reset_settings WHERE provider_account_id = ?`, provider); err != nil {
		return fmt.Errorf("clear banked reset settings: %w", err)
	}
	return nil
}
