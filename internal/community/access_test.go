package community

import (
	"encoding/json"
	"os"
	"testing"
)

func TestArticlePermissionsMatchSourceAndDoNotBroadenVisibility(t *testing.T) {
	raw, err := os.ReadFile("testdata/python-access.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Policy struct {
			Owner    string   `json:"owner_user_id"`
			ReadOnly bool     `json:"read_only"`
			Editable []string `json:"editable_platform_roles"`
		}
		Actor struct {
			User     string `json:"user_id"`
			Platform string `json:"platform_role"`
		}
		Original, Member, Expected *Role
		Visibility                 string
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	value := func(role *Role) Role {
		if role == nil {
			return ""
		}
		return *role
	}
	for i, c := range cases {
		got := EffectiveRole(Policy{OwnerID: c.Policy.Owner, ReadOnly: c.Policy.ReadOnly, EditableRoles: c.Policy.Editable}, Actor{UserID: c.Actor.User, OwnerID: c.Actor.User, PlatformRole: c.Actor.Platform}, value(c.Original), value(c.Member), c.Visibility)
		if got != value(c.Expected) {
			t.Fatalf("case %d: got %q expected %q", i, got, value(c.Expected))
		}
	}
	if got := EffectiveRole(Policy{OwnerID: "legacy-owner"}, Actor{UserID: "canonical", OwnerID: "legacy-owner"}, "", "", "members"); got != Manage {
		t.Fatal("explicit authenticated owner mapping lost")
	}
	if got := EffectiveRole(Policy{OwnerID: "source", EditableRoles: []string{"admin"}}, Actor{UserID: "viewer", OwnerID: "viewer", PlatformRole: "admin"}, "", "", "members"); got != "" {
		t.Fatal("platform administrator obtained private visibility")
	}
	if got := EffectiveRole(Policy{OwnerID: "source"}, Actor{UserID: "viewer", OwnerID: "viewer"}, "", Manage, "members"); got != Manage {
		t.Fatal("explicit article manager lost their article role")
	}
}
