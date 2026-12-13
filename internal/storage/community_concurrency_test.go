package storage

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/thought-workshop/internal/community"
)

func TestCommunityDirectoryAndFinalAuthorityDoNotBlockOtherNotes(t *testing.T) {
	for _, stage := range []string{"directory", "final-authority"} {
		t.Run(stage, func(t *testing.T) {
			store, db, _ := fixture(t)
			base := knowledge(t, store)
			ctx := context.Background()
			note, err := store.CreateNote(ctx, "owner", "source", noteBody(t, base.ID, 0, nil), Author{}, context.Context.Err)
			if err != nil {
				t.Fatal(err)
			}
			access := communityAccess("owner", "admin")
			original := access
			entered, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			wait := func(ctx context.Context) error {
				once.Do(func() { close(entered) })
				select {
				case <-release:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			if stage == "directory" {
				access.Profiles = func(ctx context.Context, ids, names []string) ([]community.Profile, error) {
					if err := wait(ctx); err != nil {
						return nil, err
					}
					return original.Profiles(ctx, ids, names)
				}
			} else {
				access.Refresh = func(ctx context.Context) error {
					var pending int
					if err := db.QueryRowContext(ctx, `SELECT count(*) FROM thought_reference_mutations WHERE state='prepared' AND json_extract("change",'$.resource_kind')='publication'`).Scan(&pending); err != nil {
						return err
					}
					if pending > 0 {
						return wait(ctx)
					}
					return nil
				}
			}
			body := parsePublish(t, 0, []map[string]any{articleSetting(note.ID, "members", 0, map[string]any{"username": "member", "role": "edit"})}, nil)
			done := make(chan error, 1)
			go func() { _, err := store.PublishCommunity(ctx, access, base.ID, "slow-publish", body); done <- err }()
			select {
			case <-entered:
			case <-time.After(2 * time.Second):
				close(release)
				t.Fatal("publication never reached controlled external call")
			}
			independent, cancel := context.WithTimeout(ctx, time.Second)
			_, writeErr := store.CreateNote(independent, "owner", "independent-write", noteBody(t, base.ID, 1, nil), Author{}, context.Context.Err)
			cancel()
			close(release)
			select {
			case publishErr := <-done:
				if publishErr != nil {
					t.Fatal("publication failed after unrelated write", publishErr)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("publication did not finish")
			}
			if writeErr != nil {
				t.Fatal("slow external lookup held the Store gate or SQLite connection", writeErr)
			}
			if rows(t, db, "SELECT count(*) FROM thought_notes WHERE is_home=0") != 2 {
				t.Fatal("independent note write was lost")
			}
		})
	}
}
func TestCommunityRevocationAfterPreparationAbortsWithoutPublishing(t *testing.T) {
	store, db, files := fixture(t)
	base := knowledge(t, store)
	ctx := context.Background()
	note, err := store.CreateNote(ctx, "owner", "source", noteBody(t, base.ID, 0, nil), Author{}, context.Context.Err)
	if err != nil {
		t.Fatal(err)
	}
	access := communityAccess("owner", "admin")
	rejected := false
	access.Refresh = func(ctx context.Context) error {
		var pending int
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM thought_reference_mutations WHERE state='prepared' AND json_extract("change",'$.resource_kind')='publication'`).Scan(&pending); err != nil {
			return err
		}
		if pending > 0 {
			rejected = true
			return fault.New(401, "unauthorized", "synthetic revoked authority")
		}
		return nil
	}
	_, err = store.PublishCommunity(ctx, access, base.ID, "revoked-publish", parsePublish(t, 0, []map[string]any{articleSetting(note.ID, "public", 0)}, nil))
	var problem *fault.Error
	if !rejected || !errors.As(err, &problem) || problem.Status != 401 {
		t.Fatal("prepared publication skipped current authority check", err)
	}
	publications, pending, publishedReferences := rows(t, db, "SELECT count(*) FROM thought_publications"), rows(t, db, "SELECT count(*) FROM thought_reference_mutations WHERE state IN ('preparing','prepared','commit','abort')"), rows(t, files, "SELECT count(*) FROM asset_reference_sets WHERE resource_kind='publication' AND resource_revision>=0")
	if publications != 0 || pending != 0 || publishedReferences != 0 {
		t.Fatal("revoked publication left visible state or uncertain preparation", publications, pending, publishedReferences)
	}
	if _, err := store.PublishCommunity(ctx, communityAccess("owner", "admin"), base.ID, "revoked-publish", parsePublish(t, 0, []map[string]any{articleSetting(note.ID, "public", 0)}, nil)); err != nil {
		t.Fatal("known rollback could not be explicitly retried", err)
	}
}
func TestPublicationCASRecheckedAfterUnlockedDirectoryRead(t *testing.T) {
	store, db, _ := fixture(t)
	base := knowledge(t, store)
	ctx := context.Background()
	note, err := store.CreateNote(ctx, "owner", "source", noteBody(t, base.ID, 0, nil), Author{}, context.Context.Err)
	if err != nil {
		t.Fatal(err)
	}
	access := communityAccess("owner", "admin")
	original := access
	entered, release := make(chan struct{}), make(chan struct{})
	access.Profiles = func(ctx context.Context, ids, names []string) ([]community.Profile, error) {
		close(entered)
		select {
		case <-release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return original.Profiles(ctx, ids, names)
	}
	body := parsePublish(t, 0, []map[string]any{articleSetting(note.ID, "public", 0)}, map[string]any{"title": "late candidate"})
	done := make(chan error, 1)
	go func() { _, err := store.PublishCommunity(ctx, access, base.ID, "late", body); done <- err }()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		close(release)
		t.Fatal("directory not entered")
	}
	winner := parsePublish(t, 0, []map[string]any{articleSetting(note.ID, "members", 0)}, map[string]any{"title": "current winner"})
	_, writeErr := store.PublishCommunity(ctx, original, base.ID, "winner", winner)
	close(release)
	err = <-done
	var problem *fault.Error
	if writeErr != nil || !errors.As(err, &problem) || problem.Status != 409 {
		t.Fatal("unlocked source change was not a CAS conflict", writeErr, err)
	}
	var title string
	if err := db.QueryRow("SELECT title FROM thought_publications").Scan(&title); err != nil || title != "current winner" {
		t.Fatal("late source overwrote publication", err)
	}
}
func TestDirectorySnapshotNeverFallsBackToRemoteInsideWrite(t *testing.T) {
	access := communityAccess("owner", "admin")
	calls := 0
	original := access.Profiles
	access.Profiles = func(ctx context.Context, ids, names []string) ([]community.Profile, error) {
		calls++
		return original(ctx, ids, names)
	}
	cached, err := snapshotDirectory(context.Background(), access, []string{"owner", "missing"}, []string{"member"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cached.profiles(context.Background(), []string{"owner", "member", "missing"}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := cached.profiles(context.Background(), []string{"unanticipated"}, nil); err == nil || calls != 1 {
		t.Fatal("unknown concurrent member triggered network fallback")
	}
}
