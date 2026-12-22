package session

import (
	"bytes"
	"context"
	"database/sql"
	_ "embed"
	"path/filepath"
	"testing"
	"time"

	"github.com/polymorfa/hypermeow/store/sqlstore"
	"github.com/polymorfa/hypermeow/types"
)

//go:embed testdata/whatsmeow-v16.sql
var whatsmeowV16Schema string

func TestHyperMeowBufferedEventCleanupStaysWithinSession(t *testing.T) {
	ctx := context.Background()
	dsn := "file:" + filepath.ToSlash(filepath.Join(t.TempDir(), "buffer.db")) + "?_pragma=foreign_keys(1)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	container := sqlstore.NewWithDB(db, "sqlite", nil)
	if err := container.Upgrade(ctx); err != nil {
		t.Fatal(err)
	}
	first := types.NewJID("15550001111", types.DefaultUserServer)
	second := types.NewJID("15550002222", types.DefaultUserServer)
	var stale, recent [32]byte
	stale[0], recent[0] = 1, 2
	now := time.Now()
	for _, id := range []types.JID{first, second} {
		device := container.NewDevice()
		if _, err := db.ExecContext(ctx, `INSERT INTO whatsmeow_device
			(jid, registration_id, noise_key, identity_key, signed_pre_key, signed_pre_key_id, signed_pre_key_sig,
			 adv_key, adv_details, adv_account_sig, adv_account_sig_key, adv_device_sig)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, X'', zeroblob(64), zeroblob(32), zeroblob(64))`,
			id.String(), device.RegistrationID, device.NoiseKey.Priv[:], device.IdentityKey.Priv[:],
			device.SignedPreKey.Priv[:], device.SignedPreKey.KeyID, device.SignedPreKey.Signature[:], device.AdvSecretKey); err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO whatsmeow_event_buffer
			(our_jid, ciphertext_hash, server_timestamp, insert_timestamp)
			VALUES (?, ?, ?, ?), (?, ?, ?, ?)`,
			id.String(), stale[:], now.Unix(), now.Add(-15*24*time.Hour).UnixMilli(),
			id.String(), recent[:], now.Unix(), now.UnixMilli()); err != nil {
			t.Fatal(err)
		}
	}
	firstStore := sqlstore.NewSQLStore(container, first)
	secondStore := sqlstore.NewSQLStore(container, second)
	if err := firstStore.DeleteOldBufferedHashes(ctx); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		store *sqlstore.SQLStore
		hash  [32]byte
		kept  bool
	}{
		{firstStore, stale, false},
		{firstStore, recent, true},
		{secondStore, stale, true},
		{secondStore, recent, true},
	} {
		event, err := tc.store.GetBufferedEvent(ctx, tc.hash)
		if err != nil || (event != nil) != tc.kept {
			t.Fatalf("event kept = %t, want %t, error = %v", event != nil, tc.kept, err)
		}
	}
}

func TestHyperMeowUpgradesPreviousRuntimeDatabaseWithoutLosingCredentials(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "existing.db")
	dsn := "file:" + filepath.ToSlash(path) + "?_pragma=foreign_keys(1)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.ExecContext(ctx, whatsmeowV16Schema); err != nil {
		t.Fatal(err)
	}
	if _, err = db.ExecContext(ctx, "CREATE TABLE whatsmeow_version (version INTEGER, compat INTEGER); INSERT INTO whatsmeow_version VALUES (16,8)"); err != nil {
		t.Fatal(err)
	}
	container := sqlstore.NewWithDB(db, "sqlite", nil)
	device := container.NewDevice()
	id := types.NewJID("15550001111", types.DefaultUserServer)
	// Seed with the historical schema. The current SDK writes columns that
	// only exist after Upgrade, so it cannot act as the v16 writer.
	if _, err = db.ExecContext(ctx, `INSERT INTO whatsmeow_device
		(jid, registration_id, noise_key, identity_key, signed_pre_key, signed_pre_key_id, signed_pre_key_sig,
		 adv_key, adv_details, adv_account_sig, adv_account_sig_key, adv_device_sig)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, X'', zeroblob(64), zeroblob(32), zeroblob(64))`,
		id.String(), device.RegistrationID, device.NoiseKey.Priv[:], device.IdentityKey.Priv[:],
		device.SignedPreKey.Priv[:], device.SignedPreKey.KeyID, device.SignedPreKey.Signature[:], device.AdvSecretKey); err != nil {
		t.Fatal(err)
	}
	if _, err = db.ExecContext(ctx, "INSERT INTO whatsmeow_chat_settings (our_jid,chat_jid,wasa_root_secret_id) VALUES (?,?,?)", id.String(), "15550002222@s.whatsapp.net", "existing-root"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.ExecContext(ctx, `INSERT INTO whatsmeow_event_buffer
		(our_jid, ciphertext_hash, plaintext, server_timestamp, insert_timestamp)
		VALUES (?, zeroblob(32), NULL, 1, 1)`, id.String()); err != nil {
		t.Fatal(err)
	}
	if err = container.Upgrade(ctx); err != nil {
		t.Fatal(err)
	}
	loaded, err := container.GetDevice(ctx, id)
	if err != nil || loaded == nil {
		t.Fatalf("lost device: %v", err)
	}
	if !bytes.Equal(loaded.IdentityKey.Priv[:], device.IdentityKey.Priv[:]) || !bytes.Equal(loaded.NoiseKey.Priv[:], device.NoiseKey.Priv[:]) || !bytes.Equal(loaded.AdvSecretKey, device.AdvSecretKey) {
		t.Fatal("credentials changed during migration")
	}
	if loaded.IsHosted {
		t.Fatal("legacy device marked as hosted during upgrade")
	}
	var version int
	if err = db.QueryRowContext(ctx, "SELECT version FROM whatsmeow_version").Scan(&version); err != nil || version != 22 {
		t.Fatalf("version=%d, error=%v", version, err)
	}
	if loaded.KyberPreKeys == nil {
		t.Fatal("migrated device lacks Kyber prekey storage")
	}
	var kyberTables int
	err = db.QueryRowContext(ctx, "SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name IN ('whatsmeow_kyber_pre_keys', 'whatsmeow_kyber_state')").Scan(&kyberTables)
	if err != nil || kyberTables != 2 {
		t.Fatalf("Kyber tables=%d, error=%v", kyberTables, err)
	}
	var publication sql.NullBool
	if err = db.QueryRowContext(ctx, "SELECT group_status FROM whatsmeow_event_buffer").Scan(&publication); err != nil || publication.Valid {
		t.Fatalf("legacy receipt classification must remain unknown: %v", err)
	}
	var secret string
	if err = db.QueryRowContext(ctx, "SELECT wasa_root_secret_id FROM whatsmeow_chat_settings").Scan(&secret); err != nil || secret != "existing-root" {
		t.Fatalf("root secret was not retained: %v", err)
	}
	var exists bool
	if err = db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='index' AND name='whatsmeow_sender_keys_sender_idx')").Scan(&exists); err != nil || !exists {
		t.Fatalf("fork migration index missing: %v", err)
	}
	if _, err = db.ExecContext(ctx, "UPDATE whatsmeow_contacts SET username='test'"); err != nil {
		t.Fatal(err)
	}
	if err = container.Upgrade(ctx); err != nil {
		t.Fatalf("repeat upgrade failed: %v", err)
	}
}
