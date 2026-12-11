package community

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"regexp"
	"slices"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/contract"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/textutil"
	"github.com/future-props-lab/thought-workshop/internal/document"
)

//go:embed schema.json
var schema []byte
var contracts = func() *contract.Bundle {
	bundle, err := contract.New(schema)
	if err != nil {
		panic(err)
	}
	return bundle
}()

type MemberInput struct {
	Username string `json:"username"`
	Role     Role   `json:"role"`
}
type ArticleInput struct {
	Note       string           `json:"note_id"`
	Expected   jsonio.Integer64 `json:"expected_revision"`
	Visibility string           `json:"visibility"`
	Active     bool             `json:"active"`
	Members    []MemberInput    `json:"members"`
}
type PublishInput struct {
	Expected    jsonio.Integer64 `json:"expected_revision"`
	Title       string           `json:"title"`
	Description string           `json:"description"`
	Active      bool             `json:"active"`
	Official    bool             `json:"is_official"`
	ReadOnly    bool             `json:"read_only"`
	Editable    []string         `json:"editable_platform_roles"`
	Articles    []ArticleInput   `json:"articles"`
	Specified   map[string]bool  `json:"-"`
}
type PermissionInput struct {
	Articles []ArticleInput `json:"articles"`
}
type Profile struct {
	ID, Username, DisplayName string
	Active                    bool
}
type Member struct {
	Username string `json:"username"`
	User     string `json:"user_id"`
	Name     string `json:"display_name"`
	Role     Role   `json:"role"`
}
type ArticleConfig struct {
	Note       string   `json:"note_id"`
	Title      string   `json:"title"`
	Revision   int64    `json:"revision"`
	Visibility string   `json:"visibility"`
	Active     bool     `json:"active"`
	Members    []Member `json:"members"`
}

func normalize[T any](name string, raw []byte) (T, error) {
	var value T
	if len(raw) > 16<<20 {
		return value, fault.New(413, "capacity", "社区请求超过大小限制")
	}
	raw, err := contracts.NormalizePython(name, raw)
	if err != nil {
		return value, err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&value); err != nil {
		return value, fault.New(422, "validation_error", "社区请求无效")
	}
	return value, nil
}
func DecodePublish(raw []byte) (PublishInput, error) {
	value, err := normalize[PublishInput]("PublishInput", raw)
	if err != nil {
		return value, err
	}
	if value.Active && len(value.Articles) == 0 {
		return value, fault.New(422, "validation_error", "开放发布需要选定文章")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return value, err
	}
	value.Specified = map[string]bool{}
	for key := range fields {
		value.Specified[key] = true
	}
	return value, nil
}
func DecodePermissions(raw []byte) (PermissionInput, error) {
	return normalize[PermissionInput]("PermissionInput", raw)
}
func DecodeFavorite(raw []byte) (bool, error) {
	value, err := normalize[struct {
		Favorite bool `json:"favorite"`
	}]("FavoriteInput", raw)
	return value.Favorite, err
}

var usernamePattern = regexp.MustCompile(`^[A-Za-z0-9._-]{3,64}$`)

func NormalizeUsername(name string) (string, error) {
	name = textutil.Trim(name)
	if !usernamePattern.MatchString(name) {
		return "", fault.New(422, "member_not_found", "成员账号不存在或不可用")
	}
	return strings.ToLower(name), nil
}
func MemberNames(articles []ArticleInput) ([]string, error) {
	names := []string{}
	for _, article := range articles {
		seen := map[string]bool{}
		for _, member := range article.Members {
			key := textutil.Fold(textutil.Trim(member.Username))
			if seen[key] {
				return nil, fault.New(422, "duplicate_member", "同一成员不能重复授权")
			}
			seen[key] = true
		}
		for _, member := range article.Members {
			name, err := NormalizeUsername(member.Username)
			if err != nil {
				return nil, err
			}
			if !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
	}
	slices.Sort(names)
	return names, nil
}

type NotePut struct {
	Expected jsonio.Integer64 `json:"expected_revision"`
	Title    string           `json:"title"`
	Document json.RawMessage  `json:"document"`
	Schema   int              `json:"schema_version"`
	Tags     []string         `json:"tags"`
}

func DecodeNotePut(raw []byte) (NotePut, error) {
	value, err := normalize[NotePut]("CommunityNotePut", raw)
	if err != nil {
		return value, err
	}
	wire, err := json.Marshal(map[string]any{"expected_revision": value.Expected, "title": value.Title, "document": value.Document, "schema_version": value.Schema, "tags": value.Tags, "knowledge_base_id": ""})
	if err != nil {
		return value, err
	}
	note, err := document.ParseNote("ThoughtNotePut", wire)
	if err != nil {
		return value, err
	}
	value.Title = note.Title
	value.Tags = note.Tags
	value.Document, err = note.Document.JSON()
	return value, err
}
