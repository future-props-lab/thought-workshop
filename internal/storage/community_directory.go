package storage

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/thought-workshop/internal/community"
)

func checkPublicationVersion(ctx context.Context, q query, id string, expected int64) error {
	current, err := getPublication(ctx, q, id, false)
	if err != nil {
		var problem *fault.Error
		if expected < 0 && errors.As(err, &problem) && problem.Status == 404 {
			return nil
		}
		return err
	}
	if current.Revision != expected {
		return fault.Revision(max(0, expected), current.Revision, map[string]any{"id": id, "revision": current.Revision})
	}
	return nil
}

func publicationDirectoryIDs(ctx context.Context, q tableQuery, id, publisher string) ([]string, error) {
	ids := []string{publisher}
	rows, err := q.QueryContext(ctx, "SELECT DISTINCT user_id FROM thought_article_members WHERE publication_id=? ORDER BY user_id", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var identity string
		if err := rows.Scan(&identity); err != nil {
			return nil, err
		}
		ids = append(ids, identity)
	}
	slices.Sort(ids)
	return slices.Compact(ids), rows.Err()
}

// snapshotDirectory performs its only external lookup without a Store gate or
// SQLite transaction. The returned per-request lookup has no remote fallback:
// an unanticipated concurrent member change aborts instead of blocking a write.
func snapshotDirectory(ctx context.Context, access CommunityAccess, ids, names []string) (CommunityAccess, error) {
	profiles, err := access.profiles(ctx, ids, names)
	if err != nil {
		return CommunityAccess{}, err
	}
	knownIDs, knownNames := map[string]bool{}, map[string]bool{}
	byID, byName := map[string]community.Profile{}, map[string]community.Profile{}
	for _, id := range ids {
		knownIDs[id] = true
	}
	for _, name := range names {
		normalized, err := community.NormalizeUsername(name)
		if err != nil {
			return CommunityAccess{}, err
		}
		knownNames[normalized] = true
	}
	for _, profile := range profiles {
		byID[profile.ID] = profile
		knownIDs[profile.ID] = true
		if name, err := community.NormalizeUsername(profile.Username); err == nil {
			byName[name] = profile
			knownNames[name] = true
		}
	}
	cached := access
	cached.Profiles = func(ctx context.Context, ids, names []string) ([]community.Profile, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		result := []community.Profile{}
		seen := map[string]bool{}
		appendProfile := func(profile community.Profile) {
			if !seen[profile.ID] {
				seen[profile.ID] = true
				result = append(result, profile)
			}
		}
		for _, id := range ids {
			if !knownIDs[id] {
				return nil, fault.New(503, "community_directory_changed", "社区成员范围已变化，请重新读取后保存")
			}
			if profile, ok := byID[id]; ok {
				appendProfile(profile)
			}
		}
		for _, raw := range names {
			name, err := community.NormalizeUsername(raw)
			if err != nil {
				return nil, err
			}
			if !knownNames[name] {
				return nil, fault.New(503, "community_directory_changed", "社区成员范围已变化，请重新读取后保存")
			}
			if profile, ok := byName[name]; ok {
				appendProfile(profile)
			}
		}
		return result, nil
	}
	return cached, nil
}

type communityPermit struct{ checked time.Time }

func (p communityPermit) valid(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if p.checked.IsZero() || time.Since(p.checked) > time.Second {
		return fault.New(503, "community_authority_stale", "授权核验等待过久，请重新提交原请求")
	}
	return nil
}

// Check current authority outside the write gate, then acquire it immediately.
// If another writer intervenes, wait without holding a gate and check again.
// A transaction accepts the check only within a short local handover interval.
func (s *Store) lockCommunityFresh(ctx context.Context, access CommunityAccess) (func(), communityPermit, error) {
	check, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for {
		if err := access.current(check); err != nil {
			return nil, communityPermit{}, err
		}
		permit := communityPermit{time.Now()}
		select {
		case s.writes <- struct{}{}:
			unlock := func() { <-s.writes }
			if err := s.resumeThoughtImportsLocked(check); err != nil {
				unlock()
				return nil, communityPermit{}, err
			}
			if permit.valid(check) != nil {
				unlock()
				if err := check.Err(); err != nil {
					return nil, communityPermit{}, err
				}
				continue
			}
			return unlock, permit, nil
		default:
			// Acquire/release only to wait for availability; no authorization that
			// predates an intervening writer is used for a publication commit.
			select {
			case s.writes <- struct{}{}:
				<-s.writes
			case <-check.Done():
				return nil, communityPermit{}, check.Err()
			}
		}
	}
}
