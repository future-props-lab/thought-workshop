package storage

import (
	"context"
	"database/sql"
	"slices"

	"github.com/future-props-lab/thought-workshop/internal/community"
)

type Publication struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Author      string   `json:"author"`
	Count       int      `json:"document_count"`
	Updated     string   `json:"updated_at"`
	Revision    int64    `json:"revision"`
	Active      bool     `json:"active"`
	Manage      bool     `json:"can_manage_library"`
	Official    bool     `json:"is_official"`
	ReadOnly    bool     `json:"read_only"`
	Editable    []string `json:"editable_platform_roles"`
	Certify     bool     `json:"can_set_official"`
	Favorite    bool     `json:"favorite"`
	Cover       *string  `json:"cover_url"`
}
type PublicationConfig struct {
	Publication *Publication              `json:"publication"`
	Articles    []community.ArticleConfig `json:"articles"`
	Certify     bool                      `json:"can_set_official"`
}
type CommunityArticle struct {
	NoteSummary
	Role       community.Role `json:"role"`
	Edit       bool           `json:"can_edit"`
	Manage     bool           `json:"can_manage"`
	Permission int64          `json:"permission_revision"`
}
type CommunityDirectory struct {
	Publication Publication        `json:"publication"`
	Documents   []CommunityArticle `json:"documents"`
}
type CommunityNote struct {
	Note       Note           `json:"note"`
	Role       community.Role `json:"role"`
	Edit       bool           `json:"can_edit"`
	Manage     bool           `json:"can_manage"`
	Permission int64          `json:"permission_revision"`
}

func publicationOutput(ctx context.Context, q query, access CommunityAccess, pub publicationRow, rows []publishedRow) (Publication, error) {
	result := Publication{ID: pub.ID, Title: pub.Title, Description: pub.Description, Author: "已注销用户", Updated: pub.Updated, Revision: pub.Revision, Active: pub.Active, Manage: access.Actor.Owns(pub.Owner), Official: pub.Official, ReadOnly: pub.ReadOnly, Editable: pub.Editable, Certify: access.Actor.CanCertify()}
	for _, row := range rows {
		if !row.Note.Home {
			result.Count++
		}
		if row.Note.UpdatedAt > result.Updated {
			result.Updated = row.Note.UpdatedAt
		}
	}
	profiles, err := access.profiles(ctx, []string{pub.Publisher}, nil)
	if err != nil {
		return result, err
	}
	for _, profile := range profiles {
		if profile.ID == pub.Publisher {
			result.Author = profile.DisplayName
			if result.Author == "" {
				result.Author = profile.Username
			}
		}
	}
	var count int
	if err := q.QueryRowContext(ctx, "SELECT count(*) FROM thought_community_favorites WHERE user_id=? AND resource_id=?", access.Actor.UserID, "community/"+pub.ID).Scan(&count); err != nil {
		return result, err
	}
	result.Favorite = count > 0
	if !result.Favorite && pub.Official {
		if err := q.QueryRowContext(ctx, "SELECT count(*) FROM thought_community_favorites f JOIN thought_official_sources s ON f.resource_id='official/'||s.library_key JOIN thought_notes n ON n.id=s.note_id WHERE f.user_id=? AND n.knowledge_base_id=? AND s.owner_user_id=?", access.Actor.UserID, pub.Knowledge, pub.Owner).Scan(&count); err != nil {
			return result, err
		}
		result.Favorite = count > 0
	}
	if pub.Cover != nil {
		url := "/v1/thought-workshop/community/publications/" + pub.ID + "/cover"
		result.Cover = &url
	}
	return result, nil
}
func articleConfig(ctx context.Context, q tableQuery, access CommunityAccess, pub publicationRow, row publishedRow) (community.ArticleConfig, error) {
	result := community.ArticleConfig{Note: row.Note.ID, Title: row.Note.Title, Revision: row.Revision, Visibility: row.Visibility, Active: row.Active, Members: []community.Member{}}
	rows, err := q.QueryContext(ctx, "SELECT user_id,role FROM thought_article_members WHERE publication_id=? AND note_id=? ORDER BY user_id", pub.ID, row.Note.ID)
	if err != nil {
		return result, err
	}
	ids := []string{}
	roles := map[string]community.Role{}
	for rows.Next() {
		var id string
		var role community.Role
		if err := rows.Scan(&id, &role); err != nil {
			rows.Close()
			return result, err
		}
		ids = append(ids, id)
		roles[id] = role
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return result, err
	}
	profiles, err := access.profiles(ctx, ids, nil)
	if err != nil {
		return result, err
	}
	byID := map[string]community.Profile{}
	for _, profile := range profiles {
		byID[profile.ID] = profile
	}
	for _, id := range ids {
		if profile, ok := byID[id]; ok {
			result.Members = append(result.Members, community.Member{Username: profile.Username, User: id, Name: profile.DisplayName, Role: roles[id]})
		}
	}
	return result, nil
}
func projectCommunityArticle(row publishedRow, visible map[string]bool) CommunityArticle {
	note := row.Note.NoteSummary
	if note.ParentID != nil && !visible[*note.ParentID] {
		note.ParentID = nil
	}
	return CommunityArticle{NoteSummary: note, Role: row.Role, Edit: row.Role.CanEdit(), Manage: row.Role.CanManage(), Permission: row.Revision}
}
func communityDirectory(ctx context.Context, q tableQuery, access CommunityAccess, pub publicationRow) (CommunityDirectory, error) {
	result := CommunityDirectory{Documents: []CommunityArticle{}}
	rows, err := visibleArticles(ctx, q, pub, access.Actor, "")
	if err != nil {
		return result, err
	}
	if len(rows) == 0 && !access.Actor.Owns(pub.Owner) {
		return result, communityMissing()
	}
	visible := map[string]bool{}
	for _, row := range rows {
		visible[row.Note.ID] = true
	}
	for _, row := range rows {
		result.Documents = append(result.Documents, projectCommunityArticle(row, visible))
	}
	result.Publication, err = publicationOutput(ctx, q, access, pub, rows)
	return result, err
}
func publicationConfig(ctx context.Context, q tableQuery, access CommunityAccess, owner, knowledge string) (PublicationConfig, error) {
	result := PublicationConfig{Articles: []community.ArticleConfig{}, Certify: access.Actor.CanCertify()}
	if !access.Actor.Owns(owner) {
		return result, communityMissing()
	}
	if _, err := loadKnowledge(ctx, q, owner, knowledge, false); err != nil {
		return result, err
	}
	pub, err := scanPublication(q.QueryRowContext(ctx, "SELECT "+publicationColumns+" FROM thought_publications p WHERE p.owner_user_id=? AND p.knowledge_base_id=?", owner, knowledge))
	if err != nil {
		var count int
		if err := q.QueryRowContext(ctx, "SELECT count(*) FROM thought_publications WHERE owner_user_id=? AND knowledge_base_id=?", owner, knowledge).Scan(&count); err != nil {
			return result, err
		}
		if count == 0 {
			return result, nil
		}
		return result, err
	}
	visible, err := visibleArticles(ctx, q, pub, access.Actor, "")
	if err != nil {
		return result, err
	}
	output, err := publicationOutput(ctx, q, access, pub, visible)
	if err != nil {
		return result, err
	}
	result.Publication = &output
	rows, err := q.QueryContext(ctx, "SELECT n.id FROM thought_published_articles c JOIN thought_notes n ON n.id=c.note_id WHERE c.publication_id=? AND n.owner_user_id=? AND n.knowledge_base_id=? AND n.deleted_at IS NULL ORDER BY n.position,n.id", pub.ID, owner, knowledge)
	if err != nil {
		return result, err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return result, err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return result, err
	}
	for _, id := range ids {
		row, err := articleRole(ctx, q, pub, access.Actor, id, true, community.Manage)
		if err != nil {
			return result, err
		}
		value, err := articleConfig(ctx, q, access, pub, row)
		if err != nil {
			return result, err
		}
		result.Articles = append(result.Articles, value)
	}
	return result, nil
}
func (s *Store) CommunityConfig(ctx context.Context, access CommunityAccess, knowledge string) (PublicationConfig, error) {
	if err := access.current(ctx); err != nil {
		return PublicationConfig{}, err
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return PublicationConfig{}, err
	}
	defer tx.Rollback()
	result, err := publicationConfig(ctx, tx, access, access.Actor.OwnerID, knowledge)
	if err != nil {
		return result, err
	}
	return result, tx.Commit()
}
func (s *Store) CommunityDirectory(ctx context.Context, access CommunityAccess, id string) (CommunityDirectory, error) {
	if err := access.current(ctx); err != nil {
		return CommunityDirectory{}, err
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return CommunityDirectory{}, err
	}
	defer tx.Rollback()
	pub, err := getPublication(ctx, tx, id, true)
	if err != nil {
		return CommunityDirectory{}, err
	}
	result, err := communityDirectory(ctx, tx, access, pub)
	if err != nil {
		return result, err
	}
	return result, tx.Commit()
}
func (s *Store) CommunityNote(ctx context.Context, access CommunityAccess, id, note string) (CommunityNote, error) {
	var result CommunityNote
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
	row, err := articleRole(ctx, tx, pub, access.Actor, note, false, community.Read)
	if err != nil {
		return result, err
	}
	visible, err := visibleArticles(ctx, tx, pub, access.Actor, "")
	if err != nil {
		return result, err
	}
	ids := []string{}
	for _, other := range visible {
		ids = append(ids, other.Note.ID)
	}
	if row.Note.ParentID != nil && !slices.Contains(ids, *row.Note.ParentID) {
		row.Note.ParentID = nil
	}
	result = CommunityNote{Note: row.Note, Role: row.Role, Edit: row.Role.CanEdit(), Manage: row.Role.CanManage(), Permission: row.Revision}
	return result, tx.Commit()
}
