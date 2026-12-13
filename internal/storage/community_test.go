package storage

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/thought-workshop/internal/community"
)

func communityAccess(user, role string) CommunityAccess {
	profiles := []community.Profile{{ID: "owner", Username: "owner", DisplayName: "Source owner", Active: true}, {ID: "member", Username: "member", DisplayName: "Member", Active: true}, {ID: "other-admin", Username: "other.admin", DisplayName: "Other admin", Active: true}, {ID: "reader", Username: "reader", DisplayName: "Reader", Active: true}}
	return CommunityAccess{Actor: community.Actor{UserID: user, OwnerID: user, PlatformRole: role}, Refresh: func(context.Context) error { return nil }, Profiles: func(ctx context.Context, ids, names []string) ([]community.Profile, error) {
		result := []community.Profile{}
		for _, profile := range profiles {
			if slices.Contains(ids, profile.ID) || slices.Contains(names, profile.Username) {
				result = append(result, profile)
			}
		}
		return result, nil
	}}
}
func parsePublish(t *testing.T, revision int64, notes []map[string]any, extras map[string]any) community.PublishInput {
	t.Helper()
	value := map[string]any{"expected_revision": revision, "title": "Published library", "articles": notes}
	for k, v := range extras {
		value[k] = v
	}
	raw, _ := json.Marshal(value)
	body, err := community.DecodePublish(raw)
	if err != nil {
		t.Fatal(err)
	}
	return body
}
func parsePermissions(t *testing.T, notes []map[string]any) community.PermissionInput {
	t.Helper()
	raw, _ := json.Marshal(map[string]any{"articles": notes})
	body, err := community.DecodePermissions(raw)
	if err != nil {
		t.Fatal(err)
	}
	return body
}
func articleSetting(id, visibility string, revision int64, members ...map[string]any) map[string]any {
	if members == nil {
		members = []map[string]any{}
	}
	return map[string]any{"note_id": id, "expected_revision": revision, "visibility": visibility, "members": members}
}

func TestCommunityArticleVisibilityDoesNotGrantSourceAccountAccess(t *testing.T) {
	store, db, _ := fixture(t)
	ctx := context.Background()
	base := knowledge(t, store)
	parentBody := noteBody(t, base.ID, 0, nil)
	parentBody.Title = "Private parent"
	parent, err := store.CreateNote(ctx, "owner", "private-parent", parentBody, Author{}, context.Context.Err)
	if err != nil {
		t.Fatal(err)
	}
	childBody := noteBody(t, base.ID, 1, nil)
	childBody.Title = "Public child"
	childBody.ParentID = &parent.ID
	child, err := store.CreateNote(ctx, "owner", "public-child", childBody, Author{}, context.Context.Err)
	if err != nil {
		t.Fatal(err)
	}
	secretBody := noteBody(t, base.ID, 2, nil)
	secretBody.Title = "Members only"
	secret, err := store.CreateNote(ctx, "owner", "secret", secretBody, Author{}, context.Context.Err)
	if err != nil {
		t.Fatal(err)
	}
	owner, member, admin, reader := communityAccess("owner", "admin"), communityAccess("member", "user"), communityAccess("other-admin", "admin"), communityAccess("reader", "user")
	body := parsePublish(t, 0, []map[string]any{articleSetting(child.ID, "public", 0), articleSetting(secret.ID, "members", 0, map[string]any{"username": " MEMBER ", "role": "manage"})}, map[string]any{"is_official": true, "read_only": true, "editable_platform_roles": []string{"user", "admin"}})
	original, _ := json.Marshal(body)
	config, err := store.PublishCommunity(ctx, owner, base.ID, "publish-once", body)
	if err != nil || config.Publication == nil || config.Publication.Revision != 1 {
		t.Fatal(config, err)
	}
	after, _ := json.Marshal(body)
	if string(original) != string(after) {
		t.Fatal("publishing mutated caller flags and changed its receipt input")
	}
	replayed, err := store.PublishCommunity(ctx, owner, base.ID, "publish-once", body)
	if err != nil || !reflect.DeepEqual(replayed, config) {
		t.Fatal("publish receipt replay", replayed, err)
	}
	pub := config.Publication.ID
	publications, err := store.CommunityPublications(ctx, reader, CommunityQuery{Limit: 24})
	if err != nil || len(publications) != 1 || publications[0].Count != 1 || publications[0].Author != "Source owner" {
		t.Fatal("visible publication catalog", publications, err)
	}
	hiddenSearch, err := store.CommunityPublications(ctx, reader, CommunityQuery{Query: "Members only", Limit: 24})
	if err != nil || len(hiddenSearch) != 0 {
		t.Fatal("private article text leaked into community search", hiddenSearch, err)
	}
	memberSearch, err := store.CommunityPublications(ctx, member, CommunityQuery{Query: "Members only", Limit: 24})
	if err != nil || len(memberSearch) != 1 || memberSearch[0].Count != 2 {
		t.Fatal("member-visible article search", memberSearch, err)
	}
	mine, err := store.CommunityPublications(ctx, reader, CommunityQuery{Mine: true, Limit: 24})
	if err != nil || len(mine) != 0 {
		t.Fatal("community visibility became source ownership", mine, err)
	}
	if _, err := store.FavoriteCommunity(ctx, reader, "community/"+pub, true); err != nil {
		t.Fatal(err)
	}
	favorites, err := store.CommunityPublications(ctx, reader, CommunityQuery{Favorites: true, Limit: 24})
	if err != nil || len(favorites) != 1 || !favorites[0].Favorite {
		t.Fatal("personal community favorite", favorites, err)
	}
	otherFavorites, err := store.CommunityFavorites(ctx, member)
	if err != nil || len(otherFavorites.Resources) != 0 {
		t.Fatal("community favorites crossed member boundary", otherFavorites, err)
	}
	if _, err := db.Exec("INSERT INTO thought_official_sources(note_id,owner_user_id,library_key,document_key) VALUES(?,?,'synthetic-guide','intro')", child.ID, "owner"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.FavoriteCommunity(ctx, reader, "official/synthetic-guide", true); err != nil {
		t.Fatal(err)
	}
	unfavorited, err := store.FavoriteCommunity(ctx, reader, "community/"+pub, false)
	if err != nil || len(unfavorited.Resources) != 0 {
		t.Fatal("official legacy favorite not removed with current publication", unfavorited, err)
	}
	management, err := store.CommunityManagement(ctx, owner, pub)
	if err != nil || len(management.Directory.Documents) != 3 {
		t.Fatal("owner management directory", management, err)
	}
	if _, err := store.CommunityManagement(ctx, member, pub); err == nil {
		t.Fatal("article manager opened private management directory")
	}
	directory, err := store.CommunityDirectory(ctx, admin, pub)
	if err != nil || len(directory.Documents) != 1 || directory.Documents[0].ID != child.ID || directory.Documents[0].ParentID != nil || directory.Documents[0].Role != community.Edit || directory.Publication.Manage {
		t.Fatal("platform role broadened visibility or exposed hidden ancestry", directory, err)
	}
	if _, err := store.CommunityNote(ctx, admin, pub, secret.ID); err == nil {
		t.Fatal("administrator saw a private article without membership")
	}
	if _, err := store.CommunityNote(ctx, reader, pub, parent.ID); err == nil {
		t.Fatal("unpublished private parent became visible")
	}
	visible, err := store.CommunityDirectory(ctx, member, pub)
	if err != nil || len(visible.Documents) != 2 || visible.Publication.Manage {
		t.Fatal("article membership granted source-library management", visible, err)
	}
	note, err := store.CommunityNote(ctx, member, pub, secret.ID)
	if err != nil || note.Role != community.Manage || !note.Manage {
		t.Fatal("explicit per-article manager role lost", note, err)
	}
	if _, err := store.CommunityConfig(ctx, member, base.ID); err == nil {
		t.Fatal("article manager obtained private library configuration")
	}
	if _, err := store.GetNote(ctx, "member", secret.ID); err == nil {
		t.Fatal("community grant opened private account route")
	}
	settings, err := store.CommunitySettings(ctx, member, pub, []string{secret.ID})
	if err != nil || len(settings) != 1 || settings[0].Members[0].User != "member" {
		t.Fatal(settings, err)
	}
	if _, err := store.CommunitySettings(ctx, member, pub, []string{child.ID}); err == nil {
		t.Fatal("article manager managed unrelated article")
	}
	permissions := parsePermissions(t, []map[string]any{articleSetting(secret.ID, "members", 1)})
	changed, err := store.CommunityPermissions(ctx, owner, pub, "revoke-member", permissions)
	if err != nil || changed[0].Revision != 2 {
		t.Fatal(changed, err)
	}
	if _, err := store.CommunityNote(ctx, member, pub, secret.ID); err == nil {
		t.Fatal("membership revocation did not apply immediately")
	}
	if _, err := store.CommunitySettings(ctx, member, pub, []string{secret.ID}); err == nil {
		t.Fatal("revoked manager retained permission settings")
	}
	// Omitted flags retain prior configuration, while explicit defaults are
	// distinct operation inputs and cannot replay another request's result.
	update := parsePublish(t, 1, []map[string]any{articleSetting(child.ID, "public", 1)}, nil)
	updated, err := store.PublishCommunity(ctx, owner, base.ID, "update-publish", update)
	if err != nil || !updated.Publication.Official || !updated.Publication.ReadOnly || len(updated.Publication.Editable) != 2 {
		t.Fatal("older client reset omitted publication flags", updated, err)
	}
	explicit := parsePublish(t, 1, []map[string]any{articleSetting(child.ID, "public", 1)}, map[string]any{"is_official": false, "read_only": true, "editable_platform_roles": []string{}})
	if _, err := store.PublishCommunity(ctx, owner, base.ID, "update-publish", explicit); err == nil {
		t.Fatal("omitted and explicit flags shared a receipt")
	}
	if _, err := store.ManageCommunity(ctx, member, pub, "manage-library", update); err == nil {
		t.Fatal("article manager changed publication")
	}
	offline := reader
	offline.Refresh = func(context.Context) error { return errors.New("generated identity outage") }
	if _, err := store.CommunityDirectory(ctx, offline, pub); err == nil {
		t.Fatal("identity outage silently allowed community read")
	}
	if _, err := store.CommunityDirectory(ctx, CommunityAccess{Actor: reader.Actor}, pub); err == nil {
		t.Fatal("missing authority silently allowed community read")
	}
}

func TestCommunityPublicationWriteRollsBackAllSettingsAndRestrictsOfficialFlags(t *testing.T) {
	store, db, _ := fixture(t)
	ctx := context.Background()
	base := knowledge(t, store)
	a, err := store.CreateNote(ctx, "owner", "a", noteBody(t, base.ID, 0, nil), Author{}, context.Context.Err)
	if err != nil {
		t.Fatal(err)
	}
	b, err := store.CreateNote(ctx, "owner", "b", noteBody(t, base.ID, 1, nil), Author{}, context.Context.Err)
	if err != nil {
		t.Fatal(err)
	}
	user := communityAccess("owner", "user")
	official := parsePublish(t, 0, []map[string]any{articleSetting(a.ID, "public", 0)}, map[string]any{"is_official": true})
	if _, err := store.PublishCommunity(ctx, user, base.ID, "forbidden-official", official); err == nil {
		t.Fatal("non-admin certified publication")
	}
	body := parsePublish(t, 0, []map[string]any{articleSetting(a.ID, "public", 0), articleSetting(b.ID, "members", 0, map[string]any{"username": "reader", "role": "read"})}, nil)
	if _, err := db.Exec("CREATE TRIGGER fail_second_article BEFORE INSERT ON thought_published_articles WHEN NEW.note_id='" + b.ID + "' BEGIN SELECT RAISE(ABORT,'injected'); END"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.PublishCommunity(ctx, user, base.ID, "publish-rollback", body); err == nil {
		t.Fatal("publication write ignored article failure")
	}
	if rows(t, db, "SELECT count(*) FROM thought_publications") != 0 || rows(t, db, "SELECT count(*) FROM thought_published_articles") != 0 || rows(t, db, "SELECT count(*) FROM thought_article_members") != 0 {
		t.Fatal("publication/permissions partly committed")
	}
	if _, err := db.Exec("DROP TRIGGER fail_second_article"); err != nil {
		t.Fatal(err)
	}
	config, err := store.PublishCommunity(ctx, user, base.ID, "publish-rollback", body)
	if err != nil || config.Publication == nil {
		t.Fatal("confirmed rollback could not retry", config, err)
	}
	duplicate := parsePublish(t, 1, []map[string]any{articleSetting(a.ID, "members", 1, map[string]any{"username": "Reader", "role": "read"}, map[string]any{"username": " reader ", "role": "edit"})}, nil)
	if _, err := store.PublishCommunity(ctx, user, base.ID, "duplicate-members", duplicate); err == nil {
		t.Fatal("duplicate member authorization")
	}
	if _, err := community.NormalizeUsername("ſam"); err == nil {
		t.Fatal("non-ASCII alias normalized into a different account")
	}
	if username, err := community.NormalizeUsername(" .Name "); err != nil || username != ".name" {
		t.Fatal("canonical username rule changed", username, err)
	}
	invalid := parsePermissions(t, []map[string]any{articleSetting(a.ID, "members", 999)})
	if _, err := store.CommunityPermissions(ctx, user, config.Publication.ID, "stale-article", invalid); err == nil {
		t.Fatal("article permission CAS ignored")
	} else if public, ok := err.(*fault.Error); !ok || public.Status != 409 {
		t.Fatal(err)
	}
}
