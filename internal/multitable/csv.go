package multitable

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/textutil"
)

type CSVSource struct {
	CSV     string    `json:"csv"`
	Header  bool      `json:"header"`
	Table   *Table    `json:"table"`
	Mapping []*string `json:"mapping"`
}
type CSVInput struct {
	CSVSource
	Expected jsonio.Integer64 `json:"expected_revision"`
}
type CSVError struct {
	Row     int    `json:"row"`
	Column  *int   `json:"column"`
	Message string `json:"message"`
}
type CSVPreview struct {
	Headers []string   `json:"headers"`
	Rows    [][]string `json:"rows"`
	Total   int        `json:"total"`
	Errors  []CSVError `json:"errors"`
}

func DecodeCSVSource(raw []byte) (CSVSource, error) { return normalize[CSVSource]("CsvSource", raw) }
func DecodeCSVInput(raw []byte) (CSVInput, error)   { return normalize[CSVInput]("CsvIn", raw) }

// ParseCSV matches the legacy strict Excel dialect: bare quotes in unquoted
// text remain text, quoted newlines remain original bytes, and trailing junk
// after a closing quote is rejected. It never evaluates spreadsheet formulas.
func ParseCSV(source CSVSource) ([]string, [][]string, error) {
	headers, rows := []string{}, [][]string{}
	if utf8.RuneCountInString(source.CSV) > 8*1024*1024 {
		return headers, rows, invalid("capacity", "CSV 超过大小限制")
	}
	text := strings.TrimLeft(source.CSV, "\ufeff")
	record := []string{}
	var field strings.Builder
	state := byte(0)
	active := false
	pushField := func() { record = append(record, field.String()); field.Reset(); state = 0 }
	pushRow := func() error {
		if active || len(record) > 0 {
			pushField()
		}
		if len(record) > 50 {
			return invalid("capacity", "CSV 超过 5,000 行或 50 列")
		}
		rows = append(rows, record)
		record = []string{}
		active = false
		state = 0
		if len(rows) > 5000+boolInt(source.Header) {
			return invalid("capacity", "CSV 超过 5,000 行或 50 列")
		}
		return nil
	}
	for i := 0; i < len(text); i++ {
		c := text[i]
		if state == 2 {
			if c == '"' {
				state = 3
			} else {
				field.WriteByte(c)
			}
			continue
		}
		if state == 3 && c == '"' {
			field.WriteByte(c)
			state = 2
			continue
		}
		if c == '\r' || c == '\n' {
			if c == '\r' {
				for i+1 < len(text) && text[i+1] == '\r' {
					i++
				}
				if i+1 < len(text) {
					if text[i+1] != '\n' {
						return headers, rows, invalid("invalid_csv", "CSV 格式无效：未加引号的字段中含有换行符")
					}
					i++
				}
			}
			if err := pushRow(); err != nil {
				return headers, rows, err
			}
			continue
		}
		if c == ',' {
			pushField()
			active = true
			continue
		}
		if state == 3 {
			return headers, rows, invalid("invalid_csv", "CSV 格式无效：结束引号后需要逗号")
		}
		if state == 0 && c == '"' {
			state = 2
			active = true
			continue
		}
		field.WriteByte(c)
		state = 1
		active = true
	}
	if state == 2 {
		return headers, rows, invalid("invalid_csv", "CSV 格式无效：数据意外结束")
	}
	if active || len(record) > 0 {
		if err := pushRow(); err != nil {
			return headers, rows, err
		}
	}
	if source.Header && len(rows) > 0 {
		headers = rows[0]
		rows = rows[1:]
	}
	return headers, rows, nil
}
func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
func CSVFields(table Table, mapping []*string) (map[string]Field, error) {
	fields := map[string]Field{}
	for _, field := range table.Fields {
		fields[field.ID] = field
	}
	used := map[string]bool{}
	for _, id := range mapping {
		if id == nil || *id == "" {
			continue
		}
		if _, ok := fields[*id]; !ok || used[*id] {
			return nil, invalid("invalid_csv", "字段映射无效")
		}
		used[*id] = true
	}
	return fields, nil
}
func PreviewCSV(source CSVSource) (CSVPreview, error) {
	result := CSVPreview{Headers: []string{}, Rows: [][]string{}, Errors: []CSVError{}}
	headers, rows, err := ParseCSV(source)
	if err != nil {
		return result, err
	}
	result.Headers = headers
	result.Total = len(rows)
	result.Rows = rows[:min(20, len(rows))]
	if source.Table == nil || source.Mapping == nil {
		return result, nil
	}
	raw, err := json.Marshal(source.Table)
	if err != nil {
		return result, err
	}
	table, err := DecodeTable(raw)
	if err != nil {
		return result, err
	}
	if err := ValidateTable(&table, nil); err != nil {
		return result, err
	}
	fields, err := CSVFields(table, source.Mapping)
	if err != nil {
		return result, err
	}
	for i, row := range rows {
		rowNumber := i + 1 + boolInt(source.Header)
		if len(row) != len(source.Mapping) {
			result.Errors = append(result.Errors, CSVError{Row: rowNumber, Message: "列数不匹配"})
			continue
		}
		for j, value := range row {
			if id := source.Mapping[j]; id != nil && *id != "" {
				if _, err := Cell(fields[*id], value, true); err != nil {
					column := j + 1
					message := err.Error()
					if public, ok := err.(*fault.Error); ok {
						message = public.Detail
					}
					result.Errors = append(result.Errors, CSVError{Row: rowNumber, Column: &column, Message: message})
				}
			}
		}
		if len(result.Errors) >= 200 {
			break
		}
	}
	result.Errors = result.Errors[:min(200, len(result.Errors))]
	return result, nil
}
func CSVValues(table Table, source CSVSource) ([]map[string]any, error) {
	_, rows, err := ParseCSV(source)
	if err != nil {
		return nil, err
	}
	fields, err := CSVFields(table, source.Mapping)
	if err != nil {
		return nil, err
	}
	result := []map[string]any{}
	for i, row := range rows {
		rowNumber := i + 1 + boolInt(source.Header)
		if len(row) != len(source.Mapping) {
			return nil, invalid("invalid_csv", fmt.Sprintf("CSV 第 %d 行列数不匹配", rowNumber))
		}
		values := map[string]any{}
		for j, text := range row {
			if id := source.Mapping[j]; id != nil && *id != "" {
				value, err := Cell(fields[*id], text, true)
				if err != nil {
					message := err.Error()
					if public, ok := err.(*fault.Error); ok {
						message = public.Detail
					}
					return nil, invalid("invalid_csv", fmt.Sprintf("CSV 第 %d 行、第 %d 列：%s", rowNumber, j+1, message))
				}
				values[*id] = value
			}
		}
		result = append(result, values)
	}
	return result, nil
}
func WriteCSV(table Table, records []Record) ([]byte, error) {
	fields := slices.Clone(table.Fields)
	slices.SortFunc(fields, func(a, b Field) int {
		if a.Position < b.Position {
			return -1
		}
		if a.Position > b.Position {
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
	var out bytes.Buffer
	out.WriteString("\ufeff")
	write := func(row []string) {
		for i, text := range row {
			if i > 0 {
				out.WriteByte(',')
			}
			if strings.ContainsAny(text, ",\"\r\n") || (len(row) == 1 && text == "") {
				out.WriteByte('"')
				out.WriteString(strings.ReplaceAll(text, "\"", "\"\""))
				out.WriteByte('"')
			} else {
				out.WriteString(text)
			}
		}
		out.WriteString("\r\n")
	}
	headers := []string{}
	for _, field := range fields {
		headers = append(headers, field.Name)
	}
	write(headers)
	for _, record := range records {
		row := []string{}
		for _, field := range fields {
			value := record.Values[field.ID]
			text := ""
			stringValue := false
			if value != nil {
				if field.Type == "single" || field.Type == "multi" {
					labels := map[string]string{}
					for _, option := range field.Options {
						labels[option.ID] = option.Label
					}
					label := func(id string) string {
						if text, found := labels[id]; found {
							return text
						}
						return id
					}
					if values, ok := stringsValue(value); ok {
						parts := []string{}
						for _, id := range values {
							parts = append(parts, label(id))
						}
						value = strings.Join(parts, ";")
					} else if id, ok := value.(string); ok {
						value = label(id)
					}
				}
				if values, ok := stringsValue(value); ok {
					value = strings.Join(values, ";")
				}
				switch v := value.(type) {
				case bool:
					if v {
						text = "true"
					} else {
						text = "false"
					}
					stringValue = true
				case string:
					text = v
					stringValue = true
				default:
					text = PythonString(value)
				}
				if trimmed := textutil.Trim(text); stringValue && len(trimmed) > 0 && strings.ContainsRune("=+-@", rune(trimmed[0])) {
					text = "'" + text
				}
			}
			row = append(row, text)
		}
		write(row)
	}
	return out.Bytes(), nil
}
