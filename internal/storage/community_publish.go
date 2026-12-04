package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"reflect"
	"slices"

	"github.com/future-props-lab/fpl-core/apphost/operations"
	"github.com/future-props-lab/fpl-kit/fault"
	"github.com/future-props-lab/fpl-kit/textutil"
	"github.com/future-props-lab/thought-workshop/internal/community"
	"github.com/google/uuid"
)

type resolvedMember struct {
	ID   string
	Role community.Role
}

func resolveCommunityMembers(ctx context.Context, access CommunityAccess, articles []community.ArticleInput) (map[string][]resolvedMember, error) {
	names, err := community.MemberNames(articles)
	if err != nil {
		return nil, err
	}
	profiles, err := access.profiles(ctx, nil, names)
	if err != nil {
		return nil, err
	}
	byName := map[string]community.Profile{}
	for _, profile := range profiles {
		name, err := community.NormalizeUsername(profile.Username)
		if err == nil {
			byName[name] = profile
		}
	}
	result := map[string][]resolvedMember{}
	seen := map[string]bool{}
	for _, article := range articles {
		if seen[article.Note] {
			return nil, fault.New(422, "duplicate_article", "文章不能重复")
		}
		seen[article.Note] = true
		members := []resolvedMember{}
		for _, member := range article.Members {
			name, err := community.NormalizeUsername(member.Username)
			if err != nil {
				return nil, err
			}
			profile, ok := byName[name]
			if !ok || !profile.Active {
				return nil, fault.New(422, "member_not_found", "成员账号不存在或不可用")
			}
			members = append(members, resolvedMember{ID: profile.ID, Role: member.Role})
		}
		result[article.Note] = members
	}
	return result, nil
}
func applyCommunitySettings(ctx context.Context, tx *sql.Tx, pub publicationRow, setting community.ArticleInput, members []resolvedMember, allowNew bool) error {
	note, _, err := loadNote(ctx, tx, pub.Owner, setting.Note)
	if err != nil {
		return communityMissing()
	}
	if note.Deleted != nil || note.KnowledgeID != pub.Knowledge {
		return communityMissing()
	}
	var revision int64
	err = tx.QueryRowContext(ctx, "SELECT revision FROM thought_published_articles WHERE publication_id=? AND note_id=?", pub.ID, setting.Note).Scan(&revision)
	if err == sql.ErrNoRows {
		if !allowNew || setting.Expected != 0 {
			return communityMissing()
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO thought_published_articles(publication_id,note_id,visibility,active,revision) VALUES(?,?,'public',1,0)", pub.ID, setting.Note); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if revision != int64(setting.Expected) {
		return fault.Revision(int64(setting.Expected), revision, map[string]any{"note_id": setting.Note, "revision": revision})
	}
	if _, err := tx.ExecContext(ctx, "UPDATE thought_published_articles SET visibility=?,active=?,revision=revision+1 WHERE publication_id=? AND note_id=? AND revision=?", setting.Visibility, setting.Active, pub.ID, setting.Note, revision); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM thought_article_members WHERE publication_id=? AND note_id=?", pub.ID, setting.Note); err != nil {
		return err
	}
	for _, member := range members {
		if _, err := tx.ExecContext(ctx, "INSERT INTO thought_article_members(publication_id,note_id,user_id,role) VALUES(?,?,?,?)", pub.ID, setting.Note, member.ID, member.Role); err != nil {
			return err
		}
	}
	return nil
}
func (s *Store) PublishCommunity(ctx context.Context, access CommunityAccess, knowledge, request string, body community.PublishInput) (PublicationConfig, error) {
	return s.publishCommunity(ctx, access, knowledge, "", request, body)
}
func (s *Store) ManageCommunity(ctx context.Context, access CommunityAccess, id, request string, body community.PublishInput) (PublicationConfig, error) {
	return s.publishCommunity(ctx, access, "", id, request, body)
}
func (s *Store) publishCommunity(ctx context.Context, access CommunityAccess, knowledge, id, request string, body community.PublishInput) (PublicationConfig, error) {
	result := PublicationConfig{}
	if err := access.current(ctx); err != nil {
		return result, err
	}
	unlock, err := s.lock(ctx)
	if err != nil {
		return result, err
	}
	defer unlock()
	owner := access.Actor.OwnerID
	if id != "" {
		pub, err := getPublication(ctx, s.db, id, false)
		if err != nil {
			return result, err
		}
		if !access.Actor.Owns(pub.Owner) {
			return result, communityMissing()
		}
		owner = pub.Owner
		knowledge = pub.Knowledge
	}
	library, err := loadKnowledge(ctx, s.db, owner, knowledge, false)
	if err != nil {
		return result, err
	}
	var exists int
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM thought_publications WHERE owner_user_id=? AND knowledge_base_id=?", owner, knowledge).Scan(&exists); err != nil {
		return result, err
	}
	var prior publicationRow
	expected := int64(-1)
	if exists > 0 {
		prior, err = scanPublication(s.db.QueryRowContext(ctx, "SELECT "+publicationColumns+" FROM thought_publications p WHERE p.owner_user_id=? AND p.knowledge_base_id=?", owner, knowledge))
		if err != nil {
			return result, err
		}
		id = prior.ID
		expected = prior.Revision
	} else {
		id = uuid.NewSHA1(uuid.NameSpaceURL, []byte("thought-publication\x00"+owner+"\x00"+knowledge)).String()
	}
	hash, err := fingerprint(map[string]any{"body": body, "specified": body.Specified, "actor": access.Actor.UserID})
	if err != nil {
		return result, err
	}
	scope := operations.Scope{Owner: owner, Kind: "thought-publication-save", Resource: id, Request: request, Fingerprint: hash}
	// Authorization is checked before an immutable receipt can be returned.
	if saved, found, err := replay[PublicationConfig](ctx, s.db, scope); found || err != nil {
		return saved, err
	}
	if (exists == 0 && body.Expected != 0) || (exists > 0 && expected != int64(body.Expected)) {
		config, err := s.CommunityConfig(ctx, access, knowledge)
		if err != nil {
			return result, err
		}
		return result, fault.Revision(int64(body.Expected), max(0, expected), config.Publication)
	}
	if exists > 0 {
		if !body.Specified["is_official"] {
			body.Official = prior.Official
		}
		if !body.Specified["read_only"] {
			body.ReadOnly = prior.ReadOnly
		}
		if !body.Specified["editable_platform_roles"] {
			body.Editable = slices.Clone(prior.Editable)
		}
	}
	body.Editable = slices.Clone(body.Editable)
	slices.Sort(body.Editable)
	body.Editable = slices.Compact(body.Editable)
	if !access.Actor.CanCertify() {
		if body.Official != prior.Official {
			return result, fault.New(403, "official_forbidden", "只有平台管理员可以设置官方标记")
		}
		roles := slices.Clone(prior.Editable)
		slices.Sort(roles)
		roles = slices.Compact(roles)
		if !slices.Equal(body.Editable, roles) {
			return result, fault.New(403, "role_grant_forbidden", "只有平台管理员可以设置角色编辑授权")
		}
	}
	members, err := resolveCommunityMembers(ctx, access, body.Articles)
	if err != nil {
		return result, err
	}
	if err := access.current(ctx); err != nil {
		return result, err
	}
	ids, err := s.cover(ctx, owner, library.CoverID)
	if err != nil {
		return result, err
	}
	changes := []referenceOutcome{{Kind: "publication", ID: id, Expected: expected, Revision: int64(body.Expected) + 1, Assets: ids}}
	return perform(ctx, s, scope, changes, func(tx *sql.Tx) (PublicationConfig, error) {
		if err := access.current(ctx); err != nil {
			return result, err
		}
		fresh, err := loadKnowledge(ctx, tx, owner, knowledge, false)
		if err != nil {
			return result, err
		}
		if !reflect.DeepEqual(fresh.CoverID, library.CoverID) {
			return result, fault.New(409, "revision_conflict", "发布封面已更新，请重新打开后保存")
		}
		if exists > 0 {
			current, err := getPublication(ctx, tx, id, false)
			if err != nil {
				return result, err
			}
			if current.Revision != int64(body.Expected) {
				return result, fault.Revision(int64(body.Expected), current.Revision, map[string]any{"id": id, "revision": current.Revision})
			}
		}
		title := textutil.Trim(body.Title)
		if title == "" {
			title = fresh.Title
		}
		roles, err := json.Marshal(body.Editable)
		if err != nil {
			return result, err
		}
		if exists == 0 {
			_, err = tx.ExecContext(ctx, "INSERT INTO thought_publications(id,owner_user_id,knowledge_base_id,publisher_id,title,description,cover_asset_id,active,is_official,read_only,editable_platform_roles,revision,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,1,?)", id, owner, knowledge, access.Actor.UserID, title, body.Description, fresh.CoverID, body.Active, body.Official, body.ReadOnly, string(roles), now())
		} else {
			_, err = tx.ExecContext(ctx, "UPDATE thought_publications SET title=?,description=?,cover_asset_id=?,active=?,is_official=?,read_only=?,editable_platform_roles=?,revision=revision+1,updated_at=? WHERE id=? AND owner_user_id=? AND revision=?", title, body.Description, fresh.CoverID, body.Active, body.Official, body.ReadOnly, string(roles), now(), id, owner, int64(body.Expected))
		}
		if err != nil {
			return result, err
		}
		pub, err := getPublication(ctx, tx, id, false)
		if err != nil {
			return result, err
		}
		for _, setting := range body.Articles {
			if err := applyCommunitySettings(ctx, tx, pub, setting, members[setting.Note], true); err != nil {
				return result, err
			}
		}
		return publicationConfig(ctx, tx, access, owner, knowledge)
	})
}
func (s *Store) CommunitySettings(ctx context.Context, access CommunityAccess, id string, notes []string) ([]community.ArticleConfig, error) {
	result := []community.ArticleConfig{}
	if len(notes) < 1 || len(notes) > 2000 {
		return result, fault.New(422, "validation_error", "文章查询范围无效")
	}
	if err := access.current(ctx); err != nil {
		return result, err
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	pub, err := getPublication(ctx, tx, id, true)
	if err != nil {
		return result, err
	}
	seen := map[string]bool{}
	for _, note := range notes {
		if seen[note] {
			continue
		}
		seen[note] = true
		row, err := articleRole(ctx, tx, pub, access.Actor, note, true, community.Manage)
		if err != nil {
			return result, err
		}
		value, err := articleConfig(ctx, tx, access, pub, row)
		if err != nil {
			return result, err
		}
		result = append(result, value)
	}
	return result, tx.Commit()
}
func (s *Store) CommunityPermissions(ctx context.Context, access CommunityAccess, id, request string, body community.PermissionInput) ([]community.ArticleConfig, error) {
	result := []community.ArticleConfig{}
	if err := access.current(ctx); err != nil {
		return result, err
	}
	unlock, err := s.lock(ctx)
	if err != nil {
		return result, err
	}
	defer unlock()
	pub, err := getPublication(ctx, s.db, id, true)
	if err != nil {
		return result, err
	}
	for _, setting := range body.Articles {
		if _, err := articleRole(ctx, s.db, pub, access.Actor, setting.Note, true, community.Manage); err != nil {
			return result, err
		}
	}
	members, err := resolveCommunityMembers(ctx, access, body.Articles)
	if err != nil {
		return result, err
	}
	if err := access.current(ctx); err != nil {
		return result, err
	}
	hash, err := fingerprint(map[string]any{"body": body, "actor": access.Actor.UserID})
	if err != nil {
		return result, err
	}
	scope := operations.Scope{Owner: pub.Owner, Kind: "thought-publication-permissions", Resource: id, Request: request, Fingerprint: hash}
	return perform(ctx, s, scope, nil, func(tx *sql.Tx) ([]community.ArticleConfig, error) {
		if err := access.current(ctx); err != nil {
			return result, err
		}
		current, err := getPublication(ctx, tx, id, true)
		if err != nil {
			return result, err
		}
		for _, setting := range body.Articles {
			if _, err := articleRole(ctx, tx, current, access.Actor, setting.Note, true, community.Manage); err != nil {
				return result, err
			}
		}
		for _, setting := range body.Articles {
			if err := applyCommunitySettings(ctx, tx, current, setting, members[setting.Note], false); err != nil {
				return result, err
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE thought_publications SET updated_at=? WHERE id=?", now(), id); err != nil {
			return result, err
		}
		for _, setting := range body.Articles {
			note, _, err := loadNote(ctx, tx, pub.Owner, setting.Note)
			if err != nil {
				return result, err
			}
			row := publishedRow{Note: note, Revision: int64(setting.Expected) + 1, Visibility: setting.Visibility, Active: setting.Active}
			value, err := articleConfig(ctx, tx, access, current, row)
			if err != nil {
				return result, err
			}
			result = append(result, value)
		}
		return result, nil
	})
}
