package multitable

import (
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/textutil"
	"slices"
)

func condition(fields map[string]Field, id, operator string, value any) (any, error) {
	field, found := fields[id]
	if !found {
		return nil, invalid("invalid_view", "视图引用无效字段")
	}
	comparison := slices.Contains([]string{"gt", "gte", "lt", "lte"}, operator)
	if comparison && field.Type != "number" && field.Type != "date" {
		return nil, invalid("invalid_filter", "此字段不支持大小比较")
	}
	if comparison && (value == nil || value == "") {
		return nil, invalid("invalid_filter", "大小比较需要有效值")
	}
	if operator == "contains" && !slices.Contains([]string{"text", "url", "single", "multi", "note", "attachment", "person"}, field.Type) {
		return nil, invalid("invalid_filter", "此字段不支持包含筛选")
	}
	if operator != "empty" && operator != "not_empty" && operator != "contains" {
		return Cell(field, value, false)
	}
	if operator == "contains" {
		text, ok := value.(string)
		if !ok {
			return nil, invalid("invalid_filter", "包含筛选需要文字或一个选项 ID")
		}
		if field.Type == "single" || field.Type == "multi" {
			found := false
			for _, option := range field.Options {
				found = found || option.ID == text
			}
			if !found {
				return nil, invalid("invalid_filter", "筛选引用的选项不存在，请先修改视图条件")
			}
		}
		if field.Type == "person" && !userID.MatchString(text) {
			return nil, invalid("invalid_filter", "包含筛选需要成员 ID")
		}
	}
	return value, nil
}
func ValidateTable(table *Table, previous *Table) error {
	if len(table.Fields) < 1 || len(table.Fields) > 50 || len(table.Views) < 1 || len(table.Views) > 30 {
		return invalid("invalid_table", "字段或视图数量无效")
	}
	fields := map[string]Field{}
	viewIDs := map[string]bool{}
	primary := table.Fields[0]
	for _, field := range table.Fields {
		if _, found := fields[field.ID]; found {
			return invalid("invalid_table", "字段或视图 ID 重复")
		}
		fields[field.ID] = field
		if field.Position < primary.Position || (field.Position == primary.Position && field.ID < primary.ID) {
			primary = field
		}
	}
	for _, view := range table.Views {
		if viewIDs[view.ID] {
			return invalid("invalid_table", "字段或视图 ID 重复")
		}
		viewIDs[view.ID] = true
	}
	if primary.Type != "text" {
		return invalid("invalid_table", "名称字段必须为文本")
	}
	if previous != nil && len(previous.Fields) > 0 {
		old := previous.Fields[0]
		for _, field := range previous.Fields {
			if field.Position < old.Position || (field.Position == old.Position && field.ID < old.ID) {
				old = field
			}
		}
		if primary.ID != old.ID {
			return invalid("invalid_table", "名称字段不能删除或移出第一列")
		}
	}
	for i := range table.Fields {
		field := &table.Fields[i]
		config := &field.Config
		if field.Type == "person" && config.Defaults != nil && len(*config.Defaults) == 0 {
			config.Defaults = nil
		}
		wrong := (config.DateFormat != nil && field.Type != "date") || ((config.Decimals != nil || config.Grouping != nil) && field.Type != "number") || ((config.Multiple != nil || config.Defaults != nil) && field.Type != "person")
		if wrong {
			return invalid("invalid_field_config", "字段「"+field.Name+"」的配置不符合类型")
		}
		if field.Type == "person" {
			defaults := []string{}
			if config.Defaults != nil {
				defaults = *config.Defaults
			}
			if !config.IsMultiple() && len(defaults) > 1 {
				return invalid("invalid_field_config", "字段「"+field.Name+"」只能有一个默认成员")
			}
			for _, id := range defaults {
				if !userID.MatchString(id) {
					return invalid("invalid_field_config", "字段「"+field.Name+"」的默认成员无效")
				}
			}
			defaults = unique(defaults)
			config.Defaults = nil
			if len(defaults) > 0 {
				config.Defaults = &defaults
			}
		}
		seen := map[string]bool{}
		for _, option := range field.Options {
			if seen[option.ID] {
				return invalid("invalid_table", "选项 ID 重复")
			}
			seen[option.ID] = true
		}
		if field.Type != "single" && field.Type != "multi" && len(field.Options) > 0 {
			return invalid("invalid_table", "只有选择字段支持选项")
		}
		fields[field.ID] = *field
	}
	grouped := map[string]bool{}
	groupIDs := map[string]bool{}
	for _, group := range table.Groups {
		if groupIDs[group.ID] {
			return invalid("invalid_group", "编组 ID 重复")
		}
		groupIDs[group.ID] = true
		if textutil.Trim(group.Name) == "" {
			return invalid("invalid_group", "编组名称不能为空")
		}
		local := map[string]bool{}
		for _, id := range group.Fields {
			if _, found := fields[id]; !found || local[id] {
				return invalid("invalid_group", "编组「"+group.Name+"」引用无效字段")
			}
			if grouped[id] {
				return invalid("invalid_group", "同一字段只能属于一个编组")
			}
			local[id] = true
			grouped[id] = true
		}
	}
	for i := range table.Views {
		view := &table.Views[i]
		config := &view.Config
		refs := append(slices.Clone(config.Order), config.Hidden...)
		for id, width := range config.Widths {
			if width < 80 || width > 800 {
				return invalid("invalid_view", "视图引用无效字段或列宽")
			}
			refs = append(refs, id)
		}
		for _, sort := range config.Sorts {
			refs = append(refs, sort.FieldID)
		}
		for _, filter := range config.Filters {
			refs = append(refs, filter.FieldID)
		}
		for _, rule := range config.Colors {
			refs = append(refs, rule.FieldID)
		}
		for _, optional := range []*string{config.Group, config.Stack, config.Date} {
			if optional != nil && *optional != "" {
				refs = append(refs, *optional)
			}
		}
		for _, id := range refs {
			if _, found := fields[id]; !found {
				return invalid("invalid_view", "视图引用无效字段或列宽")
			}
		}
		if view.Type == "kanban" && (config.Stack == nil || *config.Stack == "" || fields[*config.Stack].Type != "single") {
			return invalid("invalid_view", "看板需要单选字段")
		}
		if view.Type == "calendar" && (config.Date == nil || *config.Date == "" || fields[*config.Date].Type != "date") {
			return invalid("invalid_view", "日历需要日期字段")
		}
		rules := map[string]bool{}
		for _, rule := range config.Colors {
			if rules[rule.ID] {
				return invalid("invalid_view", "填色条件 ID 重复")
			}
			rules[rule.ID] = true
		}
		for j := range config.Filters {
			filter := &config.Filters[j]
			value, err := condition(fields, filter.FieldID, filter.Operator, filter.Value)
			if err != nil {
				return err
			}
			filter.Value = value
		}
		for j := range config.Colors {
			rule := &config.Colors[j]
			value, err := condition(fields, rule.FieldID, rule.Operator, rule.Value)
			if err != nil {
				return err
			}
			rule.Value = value
		}
	}
	return nil
}
func Validate(state *Snapshot) error {
	if len(state.Tables) < 1 || len(state.Tables) > 30 {
		return invalid("capacity", "文档需要 1–30 张数据表")
	}
	ids := map[string]bool{}
	add := func(id string) error {
		if ids[id] {
			return invalid("invalid_table", "表格实体 ID 重复")
		}
		ids[id] = true
		return nil
	}
	tableIDs := map[string]bool{}
	for i := range state.Tables {
		table := &state.Tables[i]
		if tableIDs[table.ID] {
			return invalid("capacity", "文档需要 1–30 张数据表")
		}
		tableIDs[table.ID] = true
		if err := ValidateTable(table, nil); err != nil {
			return err
		}
		if err := add(table.ID); err != nil {
			return err
		}
		for _, field := range table.Fields {
			if err := add(field.ID); err != nil {
				return err
			}
		}
		for _, view := range table.Views {
			if err := add(view.ID); err != nil {
				return err
			}
			for _, rule := range view.Config.Colors {
				if err := add(rule.ID); err != nil {
					return err
				}
			}
		}
		for _, group := range table.Groups {
			if err := add(group.ID); err != nil {
				return err
			}
		}
		records := state.Records[table.ID]
		if len(records) > 5000 {
			return invalid("capacity", "每张表最多 5,000 条记录")
		}
		fields := map[string]Field{}
		for _, field := range table.Fields {
			fields[field.ID] = field
		}
		for j := range records {
			record := &records[j]
			if err := add(record.ID); err != nil {
				return err
			}
			for id, value := range record.Values {
				field, found := fields[id]
				if !found {
					return invalid("invalid_cell", "记录引用未知字段")
				}
				normalized, err := Cell(field, value, false)
				if err != nil {
					return err
				}
				record.Values[id] = normalized
			}
		}
	}
	// A newly submitted dangling record map must not disappear during SQL
	// persistence. Historical rows stay in their own original tables.
	for id := range state.Records {
		if !tableIDs[id] {
			return invalid("invalid_table", "记录引用不存在的数据表")
		}
	}
	return nil
}

type ConversionError struct {
	RecordID string `json:"record_id"`
	FieldID  string `json:"field_id"`
	Message  string `json:"message"`
}

func ConvertRecords(table Table, records []Record, previous *Table) []ConversionError {
	old := map[string]Field{}
	if previous != nil {
		for _, field := range previous.Fields {
			old[field.ID] = field
		}
	}
	errors := []ConversionError{}
	currentIDs := map[string]bool{}
	for _, field := range table.Fields {
		currentIDs[field.ID] = true
	}
	for i := range records {
		record := &records[i]
		for _, field := range table.Fields {
			value, present := record.Values[field.ID]
			if !present {
				continue
			}
			prior, existed := old[field.ID]
			var err error
			if existed && prior.Type == field.Type && (field.Type == "single" || field.Type == "multi") {
				retained := map[string]bool{}
				for _, option := range field.Options {
					retained[option.ID] = true
				}
				selected := []string{}
				if field.Type == "multi" {
					selected, _ = stringsValue(value)
				} else if text, ok := value.(string); ok {
					selected = []string{text}
				}
				for _, id := range selected {
					if !retained[id] {
						label := ""
						for _, option := range prior.Options {
							if option.ID == id {
								label = option.Label
								break
							}
						}
						if label == "" {
							continue
						}
						err = invalid("referenced_option", "选项「"+label+"」仍被记录引用，请先修改对应记录")
						break
					}
				}
			}
			if err == nil {
				convert := !existed || prior.Type != field.Type || (prior.Type == "person" && field.Type == "person" && prior.Config.IsMultiple() != field.Config.IsMultiple())
				var normalized any
				normalized, err = Cell(field, value, convert)
				if err == nil {
					record.Values[field.ID] = normalized
				}
			}
			if err != nil {
				detail := "字段转换失败"
				if public, ok := err.(interface{ Error() string }); ok {
					detail = public.Error()
				}
				if public, ok := err.(*fault.Error); ok {
					detail = public.Detail
				}
				errors = append(errors, ConversionError{RecordID: record.ID, FieldID: field.ID, Message: detail})
			}
		}
		for id := range record.Values {
			if !currentIDs[id] {
				delete(record.Values, id)
			}
		}
	}
	return errors
}
