package multitable

import (
	"slices"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

// EntityIDs are database-owned table/field/view/record IDs. Group, option and
// color-rule IDs are local metadata and keep their existing copy semantics.
func (state Snapshot) EntityIDs() []string {
	ids := []string{}
	for _, table := range state.Tables {
		ids = append(ids, table.ID)
		for _, field := range table.Fields {
			ids = append(ids, field.ID)
		}
		for _, view := range table.Views {
			ids = append(ids, view.ID)
		}
		for _, record := range state.Records[table.ID] {
			ids = append(ids, record.ID)
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}
func (state Snapshot) Remap(mapping, notes, assets map[string]string) (Snapshot, error) {
	result, err := state.Clone()
	if err != nil {
		return result, err
	}
	get := func(id string) (string, error) {
		value, ok := mapping[id]
		if !ok || value == "" {
			return "", invalid("invalid_id", "复制缺少实体 ID 映射")
		}
		return value, nil
	}
	remapValue := func(value any, targets map[string]string) any {
		if values, ok := stringsValue(value); ok {
			result := []any{}
			for _, id := range values {
				if target, ok := targets[id]; ok {
					result = append(result, target)
				}
			}
			return result
		}
		if id, ok := value.(string); ok {
			if target, found := targets[id]; found {
				return target
			}
		}
		return value
	}
	remapPointer := func(value *string) *string {
		if value == nil {
			return nil
		}
		if id, ok := mapping[*value]; ok {
			return &id
		}
		return nil
	}
	originalRecords := result.Records
	result.Records = map[string][]Record{}
	for i := range result.Tables {
		table := &result.Tables[i]
		oldID := table.ID
		table.ID, err = get(table.ID)
		if err != nil {
			return result, err
		}
		for j := range table.Fields {
			table.Fields[j].ID, err = get(table.Fields[j].ID)
			if err != nil {
				return result, err
			}
		}
		fields := map[string]Field{}
		for _, field := range table.Fields {
			fields[field.ID] = field
		}
		for j := range table.Groups {
			for k, id := range table.Groups[j].Fields {
				table.Groups[j].Fields[k], err = get(id)
				if err != nil {
					return result, err
				}
			}
		}
		for j := range table.Views {
			view := &table.Views[j]
			view.ID, err = get(view.ID)
			if err != nil {
				return result, err
			}
			c := &view.Config
			c.Group = remapPointer(c.Group)
			c.Stack = remapPointer(c.Stack)
			c.Date = remapPointer(c.Date)
			for _, ids := range [][]string{c.Order, c.Hidden} {
				for k, id := range ids {
					ids[k], err = get(id)
					if err != nil {
						return result, err
					}
				}
			}
			widths := map[string]jsonio.Integer64{}
			for id, width := range c.Widths {
				target, err := get(id)
				if err != nil {
					return result, err
				}
				widths[target] = width
			}
			c.Widths = widths
			transform := func(id string, value any) (string, any, error) {
				mapped, err := get(id)
				if err != nil {
					return "", nil, err
				}
				switch fields[mapped].Type {
				case "note":
					value = remapValue(value, notes)
				case "attachment":
					value = remapValue(value, assets)
				}
				return mapped, value, nil
			}
			for k := range c.Filters {
				f := &c.Filters[k]
				f.FieldID, f.Value, err = transform(f.FieldID, f.Value)
				if err != nil {
					return result, err
				}
			}
			for k := range c.Colors {
				f := &c.Colors[k]
				f.FieldID, f.Value, err = transform(f.FieldID, f.Value)
				if err != nil {
					return result, err
				}
			}
			for k := range c.Sorts {
				c.Sorts[k].FieldID, err = get(c.Sorts[k].FieldID)
				if err != nil {
					return result, err
				}
			}
		}
		rows := originalRecords[oldID]
		for j := range rows {
			record := &rows[j]
			record.ID, err = get(record.ID)
			if err != nil {
				return result, err
			}
			values := map[string]any{}
			for id, value := range record.Values {
				target, err := get(id)
				if err != nil {
					return result, err
				}
				if value != nil && !Equal(value, "") {
					switch fields[target].Type {
					case "note":
						value = remapValue(value, notes)
					case "attachment":
						value = remapValue(value, assets)
					}
				}
				values[target] = value
			}
			record.Values = values
		}
		result.Records[table.ID] = rows
	}
	return result, nil
}
