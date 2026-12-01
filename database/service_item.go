package database

import (
	"database/sql"
	"errors"
)

// ServiceItem (0x77) LoadUserInfo / SaveUserInfo keep the per-player
// "ServiceItemUserInfo" the game stores server-side: an entry-ticket count and
// an opaque application buffer. Persisted so the game reads back what it saved.
func initServiceItemTable() {
	Postgres.Exec(`CREATE TABLE IF NOT EXISTS wiisportsclub_user_info (
		pid bigint PRIMARY KEY,
		num_total_entry_ticket bigint NOT NULL DEFAULT 0,
		application_buffer bytea NOT NULL DEFAULT ''::bytea,
		updated_at timestamptz NOT NULL DEFAULT now())`)
}

// LoadServiceItemUserInfo returns the saved ticket count and buffer (zero values
// when the player has never saved).
func LoadServiceItemUserInfo(pid uint32) (uint32, []byte) {
	var tickets int64
	var buf []byte
	err := Postgres.QueryRow(`SELECT num_total_entry_ticket, application_buffer FROM wiisportsclub_user_info WHERE pid = $1`, int64(pid)).Scan(&tickets, &buf)
	if err != nil || errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return uint32(tickets), buf
}

// SaveServiceItemUserInfo upserts the player's ServiceItemUserInfo.
func SaveServiceItemUserInfo(pid uint32, tickets uint32, buf []byte) error {
	_, err := Postgres.Exec(`INSERT INTO wiisportsclub_user_info (pid, num_total_entry_ticket, application_buffer)
		VALUES ($1, $2, $3)
		ON CONFLICT (pid) DO UPDATE SET num_total_entry_ticket = EXCLUDED.num_total_entry_ticket,
			application_buffer = EXCLUDED.application_buffer, updated_at = now()`, int64(pid), int64(tickets), buf)
	return err
}
