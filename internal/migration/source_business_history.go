package migration

import (
	"encoding/json"
	"strings"

	"github.com/future-props-lab/thought-workshop/internal/multitable"
)

// A record cell's meaning is determined by its table at that revision. Looking
// at today's fields loses deleted attachments and misreads converted columns.
// Reconstruct both sides of each journal entry, including the first checkpoint's
// before values. This never writes or replays a business operation.
func (s *selector) dataHistory(row map[string]any) error {
	note := sourceText(row["note_id"])
	if s.journalNote != note {
		s.journalNote, s.journal = note, nil
		s.journalRevision = -1
	}
	revision, ok := row["revision"].(int64)
	if !ok || revision < 0 || revision <= s.journalRevision {
		return ErrSourceBusiness
	}
	s.journalRevision = revision
	value, err := sourceValue(row, "changes")
	if err != nil {
		return err
	}
	items, err := sourceArray(value)
	if err != nil || value == nil {
		return ErrSourceBusiness
	}
	changes := []multitable.Change{}
	seen := map[string]bool{}
	for _, item := range items {
		m, err := sourceObject(item)
		if err != nil || len(m) != 3 {
			return ErrSourceBusiness
		}
		key, ok := m["key"].(string)
		if !ok || seen[key] {
			return ErrSourceBusiness
		}
		seen[key] = true
		parts := strings.Split(key, ":")
		if !(len(parts) == 2 && parts[0] == "table" || len(parts) == 3 && parts[0] == "record") {
			return ErrSourceBusiness
		}
		for _, id := range parts[1:] {
			if !sourceID(id) {
				return ErrSourceBusiness
			}
		}
		change := multitable.Change{Key: key}
		for _, side := range []string{"before", "after"} {
			v, exists := m[side]
			if !exists {
				return ErrSourceBusiness
			}
			if v == nil {
				continue
			}
			entity, err := sourceObject(v)
			if err != nil || entity["id"] != parts[len(parts)-1] {
				return ErrSourceBusiness
			}
			raw, err := json.Marshal(entity)
			if err != nil {
				return ErrSourceBusiness
			}
			// Source archive.normalize_entity fills optional fields in old
			// journals before comparing them with modern checkpoint entities.
			if parts[0] == "table" {
				table, e := multitable.DecodeTable(raw)
				if e != nil {
					return ErrSourceBusiness
				}
				raw, err = json.Marshal(table)
			} else {
				raw, err = multitable.NormalizeTransport("RecordSpec", raw)
			}
			if err != nil {
				return ErrSourceBusiness
			}
			if side == "before" {
				change.Before = raw
			} else {
				change.After = raw
			}
		}
		changes = append(changes, change)
	}

	var checkpoint map[string]json.RawMessage
	if row["checkpoint"] != nil {
		v, err := sourceValue(row, "checkpoint")
		if err != nil {
			return ErrSourceBusiness
		}
		// SQLAlchemy's JSON columns can store JSON null instead of SQL NULL.
		if v != nil {
			raw, err := json.Marshal(v)
			if err != nil {
				return ErrSourceBusiness
			}
			state, err := multitable.DecodeSnapshot(raw)
			if err != nil {
				return ErrSourceBusiness
			}
			checkpoint, err = multitable.Entities(state)
			if err != nil {
				return ErrSourceBusiness
			}
		}
	}
	before := cloneEntities(s.journal)
	if s.journal == nil {
		if checkpoint == nil {
			s.unresolved("table_history_anchor_missing")
			return nil
		}
		before = cloneEntities(checkpoint)
		for _, change := range changes {
			setEntity(before, change.Key, change.Before)
		}
	}
	after := cloneEntities(before)
	for _, change := range changes {
		if !multitable.Equal(before[change.Key], change.Before) {
			return ErrSourceBusiness
		}
		setEntity(after, change.Key, change.After)
	}
	if checkpoint != nil && !sameEntities(after, checkpoint) {
		return ErrSourceBusiness
	}
	for _, entities := range []map[string]json.RawMessage{before, after} {
		state, err := multitable.FromEntities(entities)
		if err != nil {
			return ErrSourceBusiness
		}
		// FromEntities intentionally ignores orphan record keys for normal history
		// reads. A retention proof must instead account for every stored entity.
		roundtrip, err := multitable.Entities(state)
		if err != nil || !sameEntities(roundtrip, entities) {
			return ErrSourceBusiness
		}
		ids, err := s.tableState(state, "changes")
		if err != nil {
			return err
		}
		s.verifyPins("data:"+note, ids, false)
	}
	s.journal = after
	return nil
}

func cloneEntities(values map[string]json.RawMessage) map[string]json.RawMessage {
	out := map[string]json.RawMessage{}
	for key, raw := range values {
		out[key] = raw
	}
	return out
}
func setEntity(values map[string]json.RawMessage, key string, raw json.RawMessage) {
	if raw == nil {
		delete(values, key)
	} else {
		values[key] = raw
	}
}
func sameEntities(a, b map[string]json.RawMessage) bool {
	if len(a) != len(b) {
		return false
	}
	for key, raw := range a {
		other, exists := b[key]
		if !exists || !multitable.Equal(raw, other) {
			return false
		}
	}
	return true
}
