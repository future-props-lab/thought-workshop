package httpapi

import (
	"context"
	"net/http"
	"slices"

	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/thought-workshop/internal/community"
	"github.com/future-props-lab/thought-workshop/internal/knowledgetools"
	"github.com/future-props-lab/thought-workshop/internal/storage"
)

func (a Thought) communityAccess(p apphost.Principal) storage.CommunityAccess {
	return storage.CommunityAccess{Actor: community.Actor{UserID: p.Account.ID, OwnerID: p.OwnerID, PlatformRole: p.Account.Role}, Refresh: p.Refresh, Profiles: func(ctx context.Context, ids, names []string) ([]community.Profile, error) {
		if a.Accounts == nil {
			return nil, fault.New(503, "account_directory_unavailable", "账号目录尚未连接")
		}
		result := []community.Profile{}
		for offset := 0; offset < max(len(ids), len(names)); offset += 1000 {
			partIDs, partNames := []string{}, []string{}
			if offset < len(ids) {
				partIDs = ids[offset:min(offset+1000, len(ids))]
			}
			if offset < len(names) {
				partNames = names[offset:min(offset+1000, len(names))]
			}
			directory, err := a.Accounts.Directory(ctx, p.Account.ID, partIDs, partNames)
			if err != nil {
				return nil, err
			}
			if directory.Caller.ID != p.Account.ID || !directory.Caller.Active || directory.Caller.PlatformRole != p.Account.Role {
				return nil, fault.New(401, "unauthorized", "Core 应用会话已失效，请重新连接")
			}
			for _, row := range directory.Profiles {
				if slices.Contains(partIDs, row.ID) || slices.Contains(partNames, row.Username) {
					result = append(result, community.Profile{ID: row.ID, Username: row.Username, DisplayName: row.DisplayName, Active: row.Active})
				}
			}
		}
		if err := p.Refresh(ctx); err != nil {
			return nil, err
		}
		return result, nil
	}}
}
func communityRoute(writing bool, next func(context.Context, apphost.Principal, string, *http.Request, http.ResponseWriter) (any, error)) http.HandlerFunc {
	return handle(func(w http.ResponseWriter, r *http.Request) error {
		p, err := apphost.Current(r.Context())
		if err != nil {
			return err
		}
		if !slices.Contains(p.Actor.Scopes, "studio:read") || (writing && !slices.Contains(p.Actor.Scopes, "studio:write")) {
			return fault.New(403, "forbidden", "当前授权不能操作社区内容")
		}
		request := ""
		if writing {
			request = operation(r)
			w.Header().Set("X-FPL-Operation-ID", request)
		}
		result, err := next(r.Context(), p, request, r, w)
		if err != nil {
			return err
		}
		w.Header().Set("Cache-Control", "private, no-store")
		jsonio.Write(w, 200, result)
		return nil
	})
}
func (a Thought) installCommunity(mux *http.ServeMux) {
	const base = "/v1/thought-workshop/community"
	mux.HandleFunc("PUT "+base+"/publications/{publication}/notes/{note}", communityRoute(true, func(ctx context.Context, p apphost.Principal, request string, r *http.Request, w http.ResponseWriter) (any, error) {
		raw, err := rawBody(w, r)
		if err != nil {
			return nil, err
		}
		body, err := community.DecodeNotePut(raw)
		if err != nil {
			return nil, err
		}
		return a.Store.SaveCommunityNote(ctx, a.communityAccess(p), r.PathValue("publication"), r.PathValue("note"), request, body, author(p))
	}))
	mux.HandleFunc("POST "+base+"/publications/{publication}/references", communityRoute(false, func(ctx context.Context, p apphost.Principal, _ string, r *http.Request, w http.ResponseWriter) (any, error) {
		raw, err := rawBody(w, r)
		if err != nil {
			return nil, err
		}
		ids, err := knowledgetools.DecodeResolve(raw)
		if err != nil {
			return nil, err
		}
		return a.Store.CommunityReferences(ctx, a.communityAccess(p), r.PathValue("publication"), ids)
	}))
	mux.HandleFunc("GET "+base+"/publications/{publication}/notes/{note}/backlinks", communityRoute(false, func(ctx context.Context, p apphost.Principal, _ string, r *http.Request, w http.ResponseWriter) (any, error) {
		offset, err := integer(r, "offset", 0)
		if err != nil {
			return nil, err
		}
		limit, err := integer(r, "limit", 40)
		if err != nil {
			return nil, err
		}
		return a.Store.CommunityBacklinks(ctx, a.communityAccess(p), r.PathValue("publication"), r.PathValue("note"), int(offset), int(limit))
	}))
	mux.HandleFunc("GET "+base+"/publications", communityRoute(false, func(ctx context.Context, p apphost.Principal, _ string, r *http.Request, w http.ResponseWriter) (any, error) {
		q := r.URL.Query()
		mine, err := boolean(r, "mine", false)
		if err != nil {
			return nil, err
		}
		favorites, err := boolean(r, "favorites", false)
		if err != nil {
			return nil, err
		}
		var official *bool
		if q.Has("official") {
			value, err := boolean(r, "official", false)
			if err != nil {
				return nil, err
			}
			official = &value
		}
		offset, err := integer(r, "offset", 0)
		if err != nil {
			return nil, err
		}
		limit, err := integer(r, "limit", 24)
		if err != nil {
			return nil, err
		}
		return a.Store.CommunityPublications(ctx, a.communityAccess(p), storage.CommunityQuery{Query: q.Get("query"), Mine: mine, Favorites: favorites, Official: official, Offset: int(offset), Limit: int(limit)})
	}))
	mux.HandleFunc("GET "+base+"/libraries/{library}/publication", communityRoute(false, func(ctx context.Context, p apphost.Principal, _ string, r *http.Request, w http.ResponseWriter) (any, error) {
		return a.Store.CommunityConfig(ctx, a.communityAccess(p), r.PathValue("library"))
	}))
	mux.HandleFunc("PUT "+base+"/libraries/{library}/publication", communityRoute(true, func(ctx context.Context, p apphost.Principal, request string, r *http.Request, w http.ResponseWriter) (any, error) {
		raw, err := rawBody(w, r)
		if err != nil {
			return nil, err
		}
		body, err := community.DecodePublish(raw)
		if err != nil {
			return nil, err
		}
		return a.Store.PublishCommunity(ctx, a.communityAccess(p), r.PathValue("library"), request, body)
	}))
	mux.HandleFunc("GET "+base+"/publications/{publication}", communityRoute(false, func(ctx context.Context, p apphost.Principal, _ string, r *http.Request, w http.ResponseWriter) (any, error) {
		return a.Store.CommunityDirectory(ctx, a.communityAccess(p), r.PathValue("publication"))
	}))
	mux.HandleFunc("GET "+base+"/publications/{publication}/notes/{note}", communityRoute(false, func(ctx context.Context, p apphost.Principal, _ string, r *http.Request, w http.ResponseWriter) (any, error) {
		return a.Store.CommunityNote(ctx, a.communityAccess(p), r.PathValue("publication"), r.PathValue("note"))
	}))
	mux.HandleFunc("GET "+base+"/publications/{publication}/management", communityRoute(false, func(ctx context.Context, p apphost.Principal, _ string, r *http.Request, w http.ResponseWriter) (any, error) {
		return a.Store.CommunityManagement(ctx, a.communityAccess(p), r.PathValue("publication"))
	}))
	mux.HandleFunc("PUT "+base+"/publications/{publication}/management", communityRoute(true, func(ctx context.Context, p apphost.Principal, request string, r *http.Request, w http.ResponseWriter) (any, error) {
		raw, err := rawBody(w, r)
		if err != nil {
			return nil, err
		}
		body, err := community.DecodePublish(raw)
		if err != nil {
			return nil, err
		}
		return a.Store.ManageCommunity(ctx, a.communityAccess(p), r.PathValue("publication"), request, body)
	}))
	mux.HandleFunc("GET "+base+"/publications/{publication}/permissions", communityRoute(false, func(ctx context.Context, p apphost.Principal, _ string, r *http.Request, w http.ResponseWriter) (any, error) {
		return a.Store.CommunitySettings(ctx, a.communityAccess(p), r.PathValue("publication"), r.URL.Query()["note_id"])
	}))
	mux.HandleFunc("PUT "+base+"/publications/{publication}/permissions", communityRoute(true, func(ctx context.Context, p apphost.Principal, request string, r *http.Request, w http.ResponseWriter) (any, error) {
		raw, err := rawBody(w, r)
		if err != nil {
			return nil, err
		}
		body, err := community.DecodePermissions(raw)
		if err != nil {
			return nil, err
		}
		return a.Store.CommunityPermissions(ctx, a.communityAccess(p), r.PathValue("publication"), request, body)
	}))
	mux.HandleFunc("GET "+base+"/favorites", communityRoute(false, func(ctx context.Context, p apphost.Principal, _ string, r *http.Request, w http.ResponseWriter) (any, error) {
		return a.Store.CommunityFavorites(ctx, a.communityAccess(p))
	}))
	mux.HandleFunc("PUT "+base+"/favorites/{namespace}/{resource}", communityRoute(true, func(ctx context.Context, p apphost.Principal, _ string, r *http.Request, w http.ResponseWriter) (any, error) {
		raw, err := rawBody(w, r)
		if err != nil {
			return nil, err
		}
		favorite, err := community.DecodeFavorite(raw)
		if err != nil {
			return nil, err
		}
		return a.Store.FavoriteCommunity(ctx, a.communityAccess(p), r.PathValue("namespace")+"/"+r.PathValue("resource"), favorite)
	}))
}
