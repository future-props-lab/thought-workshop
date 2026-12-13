package storage

import "testing"

func TestLifecycleKeepsUnconfirmedSyncAfterLocalUploads(t *testing.T) {
	store, db, _ := fixture(t)
	// Shadow the two ledgers with temporary tables to test a missing status without
	// weakening the provider's persistent NOT NULL constraints.
	_, err := db.ExecContext(t.Context(), `
		CREATE TEMP TABLE thought_community_upload_intents(state TEXT);
		INSERT INTO thought_community_upload_intents VALUES ('published'),('discarded'),('pending');
		CREATE TEMP TABLE thought_sync_tasks(status TEXT);
		INSERT INTO thought_sync_tasks VALUES ('succeeded'),('cancelled'),('failed'),('conflict'),('preview'),(NULL);`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := store.LifecycleBlockers(t.Context())
	if err != nil || len(got) != 2 ||
		got[0].Kind != "thought_community_upload_intents" || got[0].Error != "pending" ||
		got[1].Kind != "thought_sync_tasks" || got[1].Error != "unknown" {
		t.Fatalf("unexpected blockers: %+v, %v", got, err)
	}
}
