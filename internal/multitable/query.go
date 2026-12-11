package multitable

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/textutil"
)

// SQLQuery contains only server-selected SQL. All IDs, paths, labels and user
// values are bound parameters; group counts use the unpaginated predicate.
type SQLQuery struct {
	Where, Order, Group string
	Args                []any
}

func CompileQuery(table Table, query Query) (SQLQuery, error) {
	result := SQLQuery{}
	bind := func(value any) string {
		if number, ok := value.(json.Number); ok {
			if integer, err := number.Int64(); err == nil {
				value = integer
			} else if floating, err := number.Float64(); err == nil {
				value = floating
			}
		}
		result.Args = append(result.Args, value)
		return fmt.Sprintf("?%d", len(result.Args))
	}
	fields := map[string]Field{}
	for _, field := range table.Fields {
		fields[field.ID] = field
	}
	var config *ViewConfig
	for _, view := range table.Views {
		if query.View != nil && view.ID == *query.View {
			copy := view.Config
			config = &copy
			break
		}
	}
	if query.View != nil && *query.View != "" && config == nil {
		return result, fault.New(404, "not_found", "视图不存在")
	}
	rawValue := func(id string) string { return `json_extract("values",` + bind(`$."`+id+`"`) + `)` }
	value := func(id string) (string, error) {
		field, ok := fields[id]
		if !ok {
			return "", invalid("invalid_view", "视图字段不存在")
		}
		expr := rawValue(id)
		if field.Type != "single" || len(field.Options) == 0 {
			return expr, nil
		}
		parts := []string{"CASE"}
		for _, option := range field.Options {
			parts = append(parts, "WHEN "+expr+"="+bind(option.ID)+" THEN "+bind(option.Label))
		}
		return strings.Join(parts, " ") + " ELSE " + expr + " END", nil
	}
	like := func(s string) string {
		return "%" + strings.NewReplacer("/", "//", "%", "/%", "_", "/_").Replace(s) + "%"
	}
	predicates := []string{"table_id=" + bind(table.ID)}
	if query.Search != "" {
		terms := []string{}
		for _, field := range table.Fields {
			if field.Type == "note" || field.Type == "attachment" {
				continue
			}
			expr, err := value(field.ID)
			if err != nil {
				return result, err
			}
			terms = append(terms, "CAST("+expr+" AS TEXT) LIKE "+bind(like(query.Search))+" ESCAPE '/'")
			if field.Type == "multi" {
				ids := []string{}
				for _, option := range field.Options {
					if strings.Contains(textutil.Fold(option.Label), textutil.Fold(query.Search)) {
						ids = append(ids, bind(option.ID))
					}
				}
				if len(ids) > 0 {
					terms = append(terms, `EXISTS(SELECT 1 FROM json_each("values",`+bind(`$."`+field.ID+`"`)+`) AS member WHERE member.value IN (`+strings.Join(ids, ",")+`))`)
				}
			}
		}
		if len(terms) == 0 {
			predicates = append(predicates, "0")
		} else {
			predicates = append(predicates, "("+strings.Join(terms, " OR ")+")")
		}
	}
	order := []string{}
	if config != nil {
		filters := []string{}
		for _, filter := range config.Filters {
			expr, err := value(filter.FieldID)
			if err != nil {
				return result, err
			}
			field := fields[filter.FieldID]
			arg := filter.Value
			if field.Type == "single" {
				for _, option := range field.Options {
					if Equal(arg, option.ID) {
						arg = option.Label
						break
					}
				}
			}
			if _, ok := arg.([]any); ok {
				raw, err := jsonio.PythonJSONCompact(arg)
				if err != nil {
					return result, err
				}
				arg = string(raw)
			}
			if _, ok := arg.([]string); ok {
				raw, err := jsonio.PythonJSONCompact(arg)
				if err != nil {
					return result, err
				}
				arg = string(raw)
			}
			if filter.Operator == "contains" && (field.Type == "multi" || field.Type == "note" || field.Type == "attachment" || field.Type == "person" && field.Config.IsMultiple()) {
				filters = append(filters, `EXISTS(SELECT 1 FROM json_each("values",`+bind(`$."`+field.ID+`"`)+`) AS member WHERE member.value=`+bind(arg)+`)`)
				continue
			}
			var predicate string
			switch filter.Operator {
			case "eq":
				if arg == nil {
					predicate = expr + " IS NULL"
				} else {
					predicate = expr + "=" + bind(arg)
				}
			case "ne":
				if arg == nil {
					predicate = "(" + expr + " IS NULL OR " + expr + " IS NOT NULL)"
				} else {
					predicate = "(" + expr + " IS NULL OR " + expr + "!=" + bind(arg) + ")"
				}
			case "gt", "gte", "lt", "lte":
				op := map[string]string{"gt": ">", "gte": ">=", "lt": "<", "lte": "<="}[filter.Operator]
				predicate = expr + op + bind(arg)
			case "contains":
				text := ""
				if arg != nil && !Equal(arg, false) && !Equal(arg, 0) && !Equal(arg, "") {
					text = PythonString(arg)
				}
				predicate = "CAST(" + expr + " AS TEXT) LIKE " + bind(like(text)) + " ESCAPE '/'"
			case "empty":
				predicate = "(" + expr + " IS NULL OR " + expr + "='' OR " + expr + "='[]')"
			case "not_empty":
				predicate = "(" + expr + " IS NOT NULL AND " + expr + "!='' AND " + expr + "!='[]')"
			default:
				return result, invalid("invalid_filter", "不支持的筛选条件")
			}
			filters = append(filters, predicate)
		}
		if len(filters) > 0 {
			join := " AND "
			if config.Mode == "any" {
				join = " OR "
			}
			predicates = append(predicates, "("+strings.Join(filters, join)+")")
		}
		if config.Group != nil {
			expr, err := value(*config.Group)
			if err != nil {
				return result, err
			}
			order = append(order, expr+" ASC")
			result.Group = rawValue(*config.Group)
		}
		for _, sort := range config.Sorts {
			expr, err := value(sort.FieldID)
			if err != nil {
				return result, err
			}
			direction := " ASC"
			if sort.Direction == "desc" {
				direction = " DESC"
			}
			order = append(order, expr+direction)
		}
	}
	order = append(order, "position ASC", "id ASC")
	result.Where = strings.Join(predicates, " AND ")
	result.Order = strings.Join(order, ",")
	return result, nil
}
