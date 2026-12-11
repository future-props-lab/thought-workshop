package storage

import (
	"context"
	"slices"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/thought-workshop/internal/multitable"
)

type ConversionSample struct {
	Record string `json:"record_id"`
	Field  string `json:"field_id"`
	Before any    `json:"before"`
	After  any    `json:"after"`
}
type TableConversion struct {
	Valid    bool                         `json:"valid"`
	Errors   []multitable.ConversionError `json:"errors"`
	Affected int                          `json:"affected_records"`
	Samples  []ConversionSample           `json:"samples"`
}

func (s *Store) TableConversion(ctx context.Context, owner, noteID string, table multitable.Table) (TableConversion, error) {
	result := TableConversion{Errors: []multitable.ConversionError{}, Samples: []ConversionSample{}}
	before, err := s.TableSnapshot(ctx, owner, noteID)
	if err != nil {
		return result, err
	}
	return convertTableSnapshot(before, table)
}
func convertTableSnapshot(before multitable.Snapshot, table multitable.Table) (TableConversion, error) {
	result := TableConversion{Errors: []multitable.ConversionError{}, Samples: []ConversionSample{}}
	old, found := before.Table(table.ID)
	if !found {
		return result, fault.New(404, "not_found", "数据表不存在")
	}
	copy, err := before.Clone()
	if err != nil {
		return result, err
	}
	rows := copy.Records[table.ID]
	if err := multitable.ValidateTable(&table, &old); err != nil {
		return result, err
	}
	errors := multitable.ConvertRecords(table, rows, &old)
	result.Valid = len(errors) == 0
	result.Errors = errors[:min(200, len(errors))]
	result.Affected = len(rows)
	for i, r := range rows {
		keys := []string{}
		for key := range before.Records[table.ID][i].Values {
			keys = append(keys, key)
		}
		for key := range r.Values {
			if !slices.Contains(keys, key) {
				keys = append(keys, key)
			}
		}
		slices.Sort(keys)
		for _, key := range keys {
			a, b := before.Records[table.ID][i].Values[key], r.Values[key]
			if !multitable.Equal(a, b) {
				result.Samples = append(result.Samples, ConversionSample{Record: r.ID, Field: key, Before: a, After: b})
				if len(result.Samples) >= 20 {
					return result, nil
				}
			}
		}
	}
	return result, nil
}
